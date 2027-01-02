// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"strconv"
	"strings"
)

const clientRuntime = "github.com/gblgo/cloud/client"

// typeName moves a signature into the main package. Import aliases from
// different source files may refer to different packages.
func (g *generator) typeName(c clientDecl, expr ast.Expr) (string, error) {
	switch t := expr.(type) {
	case *ast.Ident:
		if t.IsExported() {
			return g.prefix(c.pkg) + t.Name, nil
		}
		if c.pkg != "" && !scalarType(t) && t.Name != "any" && t.Name != "error" {
			return "", fmt.Errorf("export type %s so main can reference it", t.Name)
		}
		return t.Name, nil
	case *ast.SelectorExpr:
		if id, ok := t.X.(*ast.Ident); ok {
			if pkg := c.imports[id.Name]; pkg != "" {
				return g.prefix(pkg) + t.Sel.Name, nil
			}
			return "", fmt.Errorf("use an explicit import alias for %s", id)
		}
	case *ast.StarExpr:
		elem, err := g.typeName(c, t.X)
		return "*" + elem, err
	case *ast.ArrayType:
		if t.Len == nil {
			elem, err := g.typeName(c, t.Elt)
			return "[]" + elem, err
		}
	case *ast.MapType:
		key, err := g.typeName(c, t.Key)
		if err != nil {
			return "", err
		}
		value, err := g.typeName(c, t.Value)
		return "map[" + key + "]" + value, err
	case *ast.IndexExpr:
		return g.genericName(c, t.X, []ast.Expr{t.Index})
	case *ast.IndexListExpr:
		return g.genericName(c, t.X, t.Indices)
	}
	return "", fmt.Errorf("unsupported client type, use a named type")
}

func (g *generator) genericName(c clientDecl, base ast.Expr, indices []ast.Expr) (string, error) {
	name, err := g.typeName(c, base)
	if err != nil {
		return "", err
	}
	var args []string
	for _, idx := range indices {
		arg, err := g.typeName(c, idx)
		if err != nil {
			return "", err
		}
		args = append(args, arg)
	}
	return name + "[" + strings.Join(args, ",") + "]", nil
}

func (g *generator) renderMethod(dst *bytes.Buffer, impl, hooks string, c clientDecl, m clientMethod) error {
	paths := make(map[string]string)
	var fields, query []string
	if hooks != "" {
		fields = append(fields, "Before:"+hooks)
	}
	fmt.Fprintf(dst, "func (%s) %s(", impl, m.name)
	var ctx string
	for i, p := range m.params {
		name := "a" + strconv.Itoa(i)
		typ, err := g.typeName(c, p.typ)
		if err != nil {
			return err
		}
		fmt.Fprintf(dst, "%s %s,", name, typ)
		switch p.binding {
		case "context":
			ctx = name
		case "path", "queryField":
			value := name
			if c.imports.matches(p.typ, "time", "Time") {
				value = name + ".Format(" + g.prefix("time") + "RFC3339Nano)"
			} else if typ != "string" {
				value = g.prefix("fmt") + "Sprint(" + name + ")"
			}
			if p.binding == "path" {
				paths["{"+p.name+"}"] = value
			} else {
				query = append(query, fmt.Sprintf("%q:{%s}", p.name, value))
			}
		default:
			// An explicit envelope is needed for a GBL route that also binds
			// path arguments. Leave the existing raw wire format untouched otherwise.
			if p.binding == "Body" && m.bodyKey != "" {
				name = fmt.Sprintf("map[string]any{%q:%s}", m.bodyKey, name)
			}
			fields = append(fields, p.binding+":"+name)
		}
	}
	if ctx == "" {
		ctx = g.prefix(framework+"/requestscope") + "Context()"
	}
	if len(query) > 0 {
		fields = append(fields, "Query:"+g.prefix("net/url")+"Values{"+strings.Join(query, ",")+"}")
	}
	dest := "nil"
	if m.result != nil {
		result, err := g.typeName(c, m.result)
		if err != nil {
			return err
		}
		fmt.Fprintf(dst, ") (out %s, err error) {\nerr = ", result)
		dest = "&out"
	} else {
		fmt.Fprint(dst, ") error {\nreturn ")
	}
	fmt.Fprintf(dst, "(%sCall{Service:%q,Method:%q,Route:%q,Path:[]string{", g.prefix(clientRuntime), c.service, m.verb, "/"+strings.Join(m.segments, "/"))
	for _, part := range m.segments {
		if value, ok := paths[part]; ok {
			fmt.Fprintf(dst, "%s,", value)
		} else {
			fmt.Fprintf(dst, "%q,", part)
		}
	}
	fmt.Fprint(dst, "},")
	for _, field := range fields {
		fmt.Fprintf(dst, "%s,", field)
	}
	fmt.Fprintf(dst, "}).Do(%s,%s)\n", ctx, dest)
	if m.result != nil {
		fmt.Fprintln(dst, "return out,err")
	}
	fmt.Fprintln(dst, "}")
	return nil
}
