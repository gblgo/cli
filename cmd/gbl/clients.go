// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A client declaration owns exactly one explicitly typed variable. Its
// declaration remains visible to Go tooling even without the build overlay.
type clientDecl struct {
	pkg, service, target string
	imports              fileImports
	methods              []clientMethod
	before               []requestHook
}

type clientMethod struct {
	pos        token.Position
	name, verb string
	bodyKey    string
	params     []clientParam
	segments   []string
	result     ast.Expr
}

type clientParam struct {
	name    string
	typ     ast.Expr
	binding string
}

func (d *discovery) parseClients(fs *token.FileSet, file *ast.File, group *ast.GenDecl, pkg string, consumed map[token.Pos]bool) error {
	for _, spec := range group.Specs {
		t := spec.(*ast.TypeSpec)
		doc := t.Doc
		if !group.Lparen.IsValid() {
			doc = group.Doc
		}
		if doc == nil {
			continue
		}
		found := false
		for _, comment := range doc.List {
			a, err := parseDirective(fs, comment)
			if err != nil {
				return err
			}
			if a.name != clientDirective {
				continue
			}
			if found {
				return fmt.Errorf("%s: duplicate @Client on %s", a.pos, t.Name)
			}
			found = true
			if pkg != "" && !canImport(d.root.ImportPath, pkg) {
				return fmt.Errorf("%s: main cannot import client package %s", a.pos, pkg)
			}
			c, err := parseClient(fs, file, t, pkg, a, consumed)
			if err != nil {
				return err
			}
			d.clients = append(d.clients, c)
			consumed[comment.Pos()] = true
		}
	}
	return nil
}

func parseClient(fs *token.FileSet, file *ast.File, t *ast.TypeSpec, pkg string, a directive, consumed map[token.Pos]bool) (clientDecl, error) {
	var c clientDecl
	iface, ok := t.Type.(*ast.InterfaceType)
	if !ok || t.Assign.IsValid() || t.TypeParams != nil || len(iface.Methods.List) == 0 {
		return c, fmt.Errorf("%s: @Client requires a nonempty, non-generic interface", a.pos)
	}
	name, err := a.serviceName()
	if err != nil {
		return c, err
	}
	c.pkg, c.service = pkg, name
	c.imports, err = importsOf(file)
	if err != nil {
		return c, err
	}
	for _, field := range iface.Methods.List {
		m, err := c.parseMethod(fs, field, consumed)
		if err != nil {
			return c, err
		}
		c.methods = append(c.methods, m)
	}

	for _, decl := range file.Decls {
		vars, ok := decl.(*ast.GenDecl)
		if !ok || vars.Tok != token.VAR {
			continue
		}
		for _, spec := range vars.Specs {
			v := spec.(*ast.ValueSpec)
			id, ok := v.Type.(*ast.Ident)
			if !ok || id.Name != t.Name.Name || len(v.Values) != 0 {
				continue
			}
			for _, target := range v.Names {
				if target.Name == "_" {
					continue
				}
				if c.target != "" {
					return c, fmt.Errorf("%s: @Client %s has multiple target variables", fs.Position(target.Pos()), t.Name)
				}
				if pkg != "" && !target.IsExported() {
					return c, fmt.Errorf("%s: export client variable %s so main can bind it", fs.Position(target.Pos()), target)
				}
				c.target = target.Name
			}
		}
	}
	if c.target == "" {
		return c, fmt.Errorf("%s: declare one uninitialized variable of type %s in this file for @Client", a.pos, t.Name)
	}
	return c, nil
}

func (a directive) serviceName() (string, error) {
	if strings.HasPrefix(a.args, "(") && strings.HasSuffix(a.args, ")") {
		raw := strings.TrimSpace(a.args[1 : len(a.args)-1])
		if s, err := strconv.Unquote(raw); err == nil && strings.HasPrefix(raw, "\"") && s != "" &&
			utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsSpace) < 0 && strings.IndexFunc(s, unicode.IsControl) < 0 && !strings.ContainsAny(s, ":/\\?#") {
			return s, nil
		}
	}
	return "", fmt.Errorf("%s: expected @%s(\"service-name\")", a.pos, a.name)
}

func (c clientDecl) parseMethod(fs *token.FileSet, field *ast.Field, consumed map[token.Pos]bool) (clientMethod, error) {
	m := clientMethod{pos: fs.Position(field.Pos())}
	fn, ok := field.Type.(*ast.FuncType)
	if !ok || len(field.Names) != 1 || field.Names[0].Name == "_" || (c.pkg != "" && !field.Names[0].IsExported()) {
		return m, fmt.Errorf("%s: @Client requires explicit methods accessible from main", m.pos)
	}
	m.name = field.Names[0].Name
	if field.Doc != nil {
		for _, comment := range field.Doc.List {
			a, err := parseDirective(fs, comment)
			if err != nil {
				return m, err
			}
			if a.name == "" {
				continue
			}
			if a.name == "BodyKey" {
				key, err := a.serviceName()
				if err != nil || !token.IsIdentifier(key) || m.bodyKey != "" {
					return m, fmt.Errorf("%s: expected one @BodyKey(\"parameterName\")", a.pos)
				}
				m.bodyKey = key
				consumed[comment.Pos()] = true
				continue
			}
			if m.verb != "" || !isHTTPDirective(a.name) {
				return m, fmt.Errorf("%s: client method %s needs exactly one HTTP annotation", a.pos, m.name)
			}
			route, err := a.routePath()
			if err != nil {
				return m, err
			}
			m.verb = strings.ToUpper(a.name)
			m.segments = strings.Split(route[1:], "/")
			consumed[comment.Pos()] = true
		}
	}
	if m.verb == "" {
		return m, fmt.Errorf("%s: missing HTTP annotation on client method %s", m.pos, m.name)
	}
	if n := fn.Results.NumFields(); n < 1 || n > 2 || len(fn.Results.List) != n || !isIdent(fn.Results.List[n-1].Type, "error") {
		return m, fmt.Errorf("%s: %s must return error or (T, error)", m.pos, m.name)
	} else if n == 2 {
		m.result = fn.Results.List[0].Type
	}
	for _, f := range fn.Params.List {
		if _, ok := f.Type.(*ast.Ellipsis); ok || len(f.Names) == 0 {
			return m, fmt.Errorf("%s: %s requires named, non-variadic parameters", m.pos, m.name)
		}
		for _, name := range f.Names {
			if name.Name == "_" {
				return m, fmt.Errorf("%s: %s requires named parameters", m.pos, m.name)
			}
			m.params = append(m.params, clientParam{name: name.Name, typ: f.Type})
		}
	}
	err := c.bindParams(&m)
	return m, err
}

func isIdent(expr ast.Expr, name string) bool {
	id, ok := expr.(*ast.Ident)
	return ok && id.Name == name
}

func scalarType(expr ast.Expr) bool {
	id, ok := expr.(*ast.Ident)
	if !ok {
		return false
	}
	switch id.Name {
	case "string", "bool", "byte", "rune", "int", "int8", "int16", "int32", "int64",
		"uint", "uint8", "uint16", "uint32", "uint64", "uintptr", "float32", "float64":
		return true
	}
	return false
}

type fileImports map[string]string

func importsOf(file *ast.File) (fileImports, error) {
	imports := make(fileImports, len(file.Imports))
	for _, imp := range file.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			return nil, err
		}
		alias := path.Base(p)
		if imp.Name != nil {
			alias = imp.Name.Name
		}
		imports[alias] = p
	}
	return imports, nil
}

func (imports fileImports) matches(expr ast.Expr, pkg, name string) bool {
	sel, ok := ast.Unparen(expr).(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && imports[id.Name] == pkg
}

func (c clientDecl) bindParams(m *clientMethod) error {
	paths := make(map[string]bool)
	for _, segment := range m.segments {
		if segment == "" || segment == "." || segment == ".." || !utf8.ValidString(segment) || strings.ContainsAny(segment, "?#\\") {
			return fmt.Errorf("%s: invalid client path segment %q", m.pos, segment)
		}
		if strings.ContainsAny(segment, "{}") {
			if !strings.HasPrefix(segment, "{") || !strings.HasSuffix(segment, "}") || !token.IsIdentifier(segment[1:len(segment)-1]) {
				return fmt.Errorf("%s: invalid client parameter %q", m.pos, segment)
			}
			paths[segment[1:len(segment)-1]] = true
		}
	}
	seen := map[string]bool{}
	for i := range m.params {
		p := &m.params[i]
		switch {
		case c.imports.matches(p.typ, "context", "Context"):
			if seen["context"] {
				return fmt.Errorf("%s: duplicate context in %s", m.pos, m.name)
			}
			if i != 0 {
				return fmt.Errorf("%s: context.Context must be the first parameter of %s", m.pos, m.name)
			}
			p.binding = "context"
		case paths[p.name]:
			if !scalarType(p.typ) && !c.imports.matches(p.typ, "time", "Time") {
				return fmt.Errorf("%s: path parameter %s must be a string, boolean, number or time.Time", m.pos, p.name)
			}
			p.binding = "path"
			paths[p.name] = false
			continue
		case c.imports.matches(p.typ, "net/http", "Header"):
			p.binding = "Header"
		case c.imports.matches(p.typ, "net/url", "Values"):
			p.binding = "Query"
		case m.verb == "POST" || m.verb == "PUT" || m.verb == "PATCH":
			p.binding = "Body"
		default:
			if !scalarType(p.typ) && !c.imports.matches(p.typ, "time", "Time") {
				return fmt.Errorf("%s: query parameter %s must be a string, boolean, number or time.Time, or use url.Values", m.pos, p.name)
			}
			p.binding = "queryField"
			seen[p.binding] = true
			continue
		}
		if seen[p.binding] {
			return fmt.Errorf("%s: %s has multiple %s arguments", m.pos, m.name, p.binding)
		}
		seen[p.binding] = true
	}
	if m.bodyKey != "" && !seen["Body"] {
		return fmt.Errorf("%s: @BodyKey needs a JSON body", m.pos)
	}
	if seen["Query"] && seen["queryField"] {
		return fmt.Errorf("%s: %s cannot mix url.Values with individual query parameters", m.pos, m.name)
	}
	for _, segment := range m.segments {
		if !strings.HasPrefix(segment, "{") {
			continue
		}
		name := segment[1 : len(segment)-1]
		if paths[name] {
			return fmt.Errorf("%s: %s has no parameter for %s", m.pos, m.name, segment)
		}
	}
	return nil
}
