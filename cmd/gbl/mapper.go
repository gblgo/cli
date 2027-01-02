// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/gblgo/cli/cmd/gbl/internal/overlay"
)

const ormPath = "github.com/gblgo/contrib/orm/gorm"

// Generate proxies next to the original declarations in the build overlay.
// This keeps package-private models usable and leaves the IDE's source intact.
type databaseEditor struct {
	*launchEditor
	fs       *token.FileSet
	paths    fileImports
	consumed map[token.Pos]bool
}

func (d *discovery) parseDatabase(fs *token.FileSet, src *ast.File, path, pkg string, data []byte, used map[token.Pos]bool) error {
	if !bytes.Contains(data, []byte("BaseMapper")) && !bytes.Contains(data, []byte("@Mapper")) && !bytes.Contains(data, []byte("Transactional")) && !bytes.Contains(data, []byte("@TCC")) {
		return nil
	}
	paths, err := importsOf(src)
	if err != nil {
		return err
	}
	file := &launchFile{path: path, src: data, tree: src, tokens: fs.File(src.Pos())}
	r := databaseEditor{&launchEditor{launchFile: file, names: make(map[string]bool)}, fs, paths, used}
	ast.Inspect(src, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			r.names[id.Name] = true
		}
		return true
	})
	for _, decl := range src.Decls {
		switch x := decl.(type) {
		case *ast.GenDecl:
			switch x.Tok {
			case token.TYPE:
				for _, spec := range x.Specs {
					t := spec.(*ast.TypeSpec)
					doc := t.Doc
					if !x.Lparen.IsValid() {
						doc = x.Doc
					}
					a, err := r.one(doc, "Mapper", "TCC")
					if err != nil {
						return err
					}
					if a.name == "TCC" {
						if err := r.tcc(t, a); err != nil {
							return err
						}
						if pkg != "" {
							if d.tccPackages == nil {
								d.tccPackages = make(map[string]bool)
							}
							d.tccPackages[pkg] = true
						}
					} else if a.name != "" {
						if err := r.mapper(t, a); err != nil {
							return err
						}
					}
				}
			case token.VAR:
				for _, spec := range x.Specs {
					v := spec.(*ast.ValueSpec)
					if len(v.Values) == 0 {
						if ctor := r.base(v.Type); ctor != "" {
							r.initialize(v, ctor)
						}
					}
				}
			}
		case *ast.FuncDecl:
			a, err := r.one(x.Doc, "Transactional", "GlobalTransactional")
			if err != nil {
				return err
			}
			if a.name != "" {
				if err := r.transaction(x, a, d.signatures); err != nil {
					return err
				}
			}
		}
	}
	if len(r.edits) == 0 && r.generated.Len() == 0 {
		return nil
	}
	out, err := r.render()
	if err != nil {
		return err
	}
	if d.databaseSources == nil {
		d.databaseSources = make(overlay.Sources)
	}
	d.databaseSources[path] = out
	return nil
}

func (r *databaseEditor) one(doc *ast.CommentGroup, names ...string) (directive, error) {
	var found directive
	if doc != nil {
		for _, c := range doc.List {
			a, err := parseDirective(r.fs, c)
			if err != nil {
				return found, err
			}
			if !slices.Contains(names, a.name) {
				continue
			}
			if found.name != "" {
				return found, fmt.Errorf("%s: cannot combine @%s and @%s", a.pos, found.name, a.name)
			}
			found = a
			r.consumed[c.Pos()] = true
		}
	}
	return found, nil
}

func (r *databaseEditor) source(n ast.Node) string {
	return string(r.src[r.tokens.Offset(n.Pos()):r.tokens.Offset(n.End())])
}

// Wrapper locals must not shadow imports, result types or builtins such as
// error. Keep the original names for SQL lookup and the user's function body.
func (r *databaseEditor) wrapperParams(fields *ast.FieldList) (string, map[string]string) {
	names := make(map[string]string)
	var params []string
	next := 0
	for _, field := range fields.List {
		var group []string
		for _, id := range field.Names {
			// Each wrapper has its own scope. Reuse generated names between
			// methods without scanning every preceding method's parameters.
			local := "gblArg" + strconv.Itoa(next)
			for r.names[local] {
				next++
				local = "gblArg" + strconv.Itoa(next)
			}
			next++
			names[id.Name] = local
			group = append(group, local)
		}
		params = append(params, strings.Join(group, ",")+" "+r.source(field.Type))
	}
	return "(" + strings.Join(params, ",") + ")", names
}

func (r *databaseEditor) prefixFor(path, name string) string {
	if alias := r.qualifier(path, name); alias != "" {
		return alias + "."
	}
	return ""
}

func (r *databaseEditor) base(expr ast.Expr) string {
	t, ok := expr.(*ast.IndexListExpr)
	if !ok || len(t.Indices) != 2 || !r.paths.matches(t.X, ormPath, "BaseMapper") {
		return ""
	}
	return r.prefixFor(ormPath, "gorm") + "NewMapper[" + r.source(t.Indices[0]) + "," + r.source(t.Indices[1]) + "]()"
}

func (r *databaseEditor) initialize(v *ast.ValueSpec, ctor string) {
	// Initialize before user init functions or other variable initializers.
	r.insert(v.Type.End(), " = "+strings.Repeat(ctor+",", len(v.Names)-1)+ctor)
}

func (r *databaseEditor) mapper(t *ast.TypeSpec, a directive) error {
	it, ok := t.Type.(*ast.InterfaceType)
	if a.args != "" || !ok || t.Assign.IsValid() || t.TypeParams != nil || len(it.Methods.List) == 0 {
		return fmt.Errorf("%s: @Mapper requires a nonempty, non-generic interface", a.pos)
	}
	proxy := r.unique("gblMapper_" + t.Name.Name)
	var embedded, init string
	for _, field := range it.Methods.List {
		if len(field.Names) == 0 {
			ctor := r.base(field.Type)
			if ctor == "" || embedded != "" {
				return fmt.Errorf("%s: embed only one orm.BaseMapper[Model, Key]", r.fs.Position(field.Pos()))
			}
			embedded = r.source(field.Type)
			init = "BaseMapper:" + ctor
			continue
		}
		if err := r.sqlMethod(proxy, field); err != nil {
			return err
		}
	}
	fmt.Fprintf(&r.generated, "type %s struct{%s}\n", proxy, embedded)
	found := false
	for _, decl := range r.tree.Decls {
		group, ok := decl.(*ast.GenDecl)
		if !ok || group.Tok != token.VAR {
			continue
		}
		for _, spec := range group.Specs {
			v := spec.(*ast.ValueSpec)
			if id, ok := v.Type.(*ast.Ident); ok && id.Name == t.Name.Name && len(v.Values) == 0 {
				r.initialize(v, proxy+"{"+init+"}")
				found = true
			}
		}
	}
	if !found {
		return fmt.Errorf("%s: declare an uninitialized variable of type %s in this file for @Mapper", a.pos, t.Name)
	}
	return nil
}

// Flatten grouped results and remove result names for the generated signature.
func (r *databaseEditor) results(fn *ast.FuncType) ([]string, bool) {
	var fields []string
	if fn.Results != nil {
		for _, f := range fn.Results.List {
			for range max(1, len(f.Names)) {
				fields = append(fields, r.source(f.Type))
			}
		}
	}
	if len(fields) > 0 && fields[len(fields)-1] == "error" {
		return fields[:len(fields)-1], true
	}
	return fields, false
}

func signature(values []string, hasError bool) string {
	if hasError {
		values = append(slices.Clone(values), "error")
	}
	if len(values) == 0 {
		return ""
	}
	return "(" + strings.Join(values, ",") + ")"
}

func (r *databaseEditor) sqlMethod(proxy string, field *ast.Field) error {
	fn, ok := field.Type.(*ast.FuncType)
	if !ok || len(field.Names) != 1 || field.Names[0].Name == "_" {
		return fmt.Errorf("%s: expected Mapper method", r.fs.Position(field.Pos()))
	}
	a, err := r.one(field.Doc, "Select", "Insert", "Update", "Delete")
	if err != nil {
		return err
	}
	if a.name == "" {
		return fmt.Errorf("%s: Mapper method %s requires @Select, @Insert, @Update or @Delete", r.fs.Position(field.Pos()), field.Names[0])
	}
	raw := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(a.args, "("), ")"))
	query, err := strconv.Unquote(raw)
	if err != nil || !strings.HasPrefix(a.args, "(") || !strings.HasSuffix(a.args, ")") || strings.TrimSpace(query) == "" || raw[0] == '\'' {
		return fmt.Errorf("%s: expected @%s(\"SQL\")", a.pos, a.name)
	}
	type input struct{ binary, used bool }
	params := make(map[string]input)
	var names []string
	for _, f := range fn.Params.List {
		if _, variadic := f.Type.(*ast.Ellipsis); variadic || len(f.Names) == 0 {
			return fmt.Errorf("%s: SQL parameters must be named and non-variadic", a.pos)
		}
		slice, ok := ast.Unparen(f.Type).(*ast.ArrayType)
		isBytes := ok && slice.Len == nil && (isIdent(ast.Unparen(slice.Elt), "byte") || isIdent(ast.Unparen(slice.Elt), "uint8"))
		for _, p := range f.Names {
			if p.Name == "_" {
				return fmt.Errorf("%s: SQL parameters must be named", a.pos)
			}
			params[p.Name] = input{binary: isBytes}
			names = append(names, p.Name)
		}
	}
	markers := sqlParameters(query)
	for i, param := range markers {
		info, ok := params[param.name]
		if !ok {
			return fmt.Errorf("%s: unknown SQL parameter @%s", a.pos, param.name)
		}
		info.used = true
		params[param.name] = info
		markers[i].binary = info.binary
	}
	for _, param := range names {
		if !params[param].used {
			return fmt.Errorf("%s: unused SQL parameter %s", a.pos, param)
		}
	}
	values, hasError := r.results(fn)
	prefix := r.prefixFor(ormPath, "gorm")
	method := "Exec"
	if a.name == "Select" {
		if len(values) != 1 {
			return fmt.Errorf("%s: @Select requires one result and optional error", a.pos)
		}
		method = "Select[" + values[0] + "]"
	} else if len(values) > 1 || len(values) == 1 && values[0] != "int64" {
		return fmt.Errorf("%s: @%s accepts optional affected rows (int64) and optional error", a.pos, a.name)
	}
	decl, locals := r.wrapperParams(fn.Params)
	call := fmt.Sprintf("%s%s(%s)", prefix, method, r.sqlArguments(query, markers, locals))
	fmt.Fprintf(&r.generated, "func (%s) %s%s%s {\n", proxy, field.Names[0], decl, signature(values, hasError))
	switch {
	case !hasError:
		if len(values) > 0 {
			r.generated.WriteString("return ")
		}
		fmt.Fprintf(&r.generated, "%sMust(%s)\n", prefix, call)
	case len(values) == 0:
		e := r.unique("gblErr")
		fmt.Fprintf(&r.generated, "_,%s:=%s;return %s\n", e, call, e)
	default:
		fmt.Fprintf(&r.generated, "return %s\n", call)
	}
	r.generated.WriteString("}\n")
	return nil
}
