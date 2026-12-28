// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"strings"
)

// canImport mirrors Go's module rule for the innermost internal directory.
func canImport(root, pkg string) bool {
	i := strings.LastIndex(pkg+"/", "/internal/")
	if i < 0 {
		return true
	}
	parent := pkg[:i]
	return root == parent || strings.HasPrefix(root, parent+"/")
}

// register accepts function directives only on ordinary package functions.
func (d *discovery) register(file *ast.File, fn *ast.FuncDecl, pkg string, a directive) error {
	id := fn.Name.Name
	if isTaskDirective(a.name) {
		return validateTaskDirective(fn, a)
	}
	if a.name == clientDirective {
		return fmt.Errorf("%s: @Client must be above an interface declaration", a.pos)
	}
	ordinary := fn.Recv == nil && fn.Body != nil && fn.Type.TypeParams == nil
	if a.name == scanDirective {
		if pkg != "" || !isMainFunction(fn) {
			return fmt.Errorf("%s: @Scan must be above func main() in the application package", a.pos)
		}
		return d.plan.setScan(a.args, a.pos)
	}
	if a.name == groupDirective {
		return fmt.Errorf("%s: @Group must be above the package declaration", a.pos)
	}
	if !ordinary || id == "_" || id == "init" || (pkg == "" && id == mainName) {
		if a.name == beforeRequestDirective {
			return fmt.Errorf("%s: @BeforeRequest requires an ordinary package function", a.pos)
		}
		return fmt.Errorf("%s: route %s must be an ordinary package function", a.pos, id)
	}
	if pkg != "" && !canImport(d.root.ImportPath, pkg) {
		return fmt.Errorf("%s: @Scan selected internal package %s which %s cannot import",
			a.pos, pkg, d.root.ImportPath)
	}
	if pkg != "" && !fn.Name.IsExported() {
		return fmt.Errorf("%s: export handler %s so main can reference it", a.pos, id)
	}
	if a.name == beforeRequestDirective {
		return d.registerBeforeRequest(file, fn, pkg, a)
	}
	if a.name == consumerDirective {
		return d.registerConsumer(file, fn, pkg, a)
	}
	if fn.Type.Results.NumFields() > 1 {
		return fmt.Errorf("%s: route %s must have at most one return value", a.pos, id)
	}
	names := make([]string, 0, fn.Type.Params.NumFields())
	for _, field := range fn.Type.Params.List {
		if _, variadic := field.Type.(*ast.Ellipsis); variadic {
			return fmt.Errorf("%s: variadic route %s is not supported", a.pos, id)
		}
		if len(field.Names) == 0 {
			names = append(names, "")
		}
		for _, name := range field.Names {
			names = append(names, name.Name)
		}
	}
	path, err := a.routePath()
	if err != nil {
		return err
	}
	d.routes.calls = append(d.routes.calls, routeCall{method: a.name, path: path, pkg: pkg, name: id, paramNames: names})
	return nil
}

// packageGroup gives one package a route prefix without middleware or inheritance.
type packageGroup struct {
	// path is the package prefix as written.
	path string
	// pos identifies the sole declaration of the prefix.
	pos token.Position
}

// setGroup validates and records a package's single prefix declaration.
func (d *discovery) setGroup(pkg string, a directive) error {
	if previous, ok := d.groups[pkg]; ok {
		return fmt.Errorf("%s: duplicate @Group (first declared at %s)", a.pos, previous.pos)
	}
	path, err := a.routePath()
	if err != nil {
		return err
	}
	if d.groups == nil {
		d.groups = make(map[string]packageGroup)
	}
	d.groups[pkg] = packageGroup{path: path, pos: a.pos}
	return nil
}

// routeSet retains annotated functions in source discovery order.
type routeSet struct {
	// calls carries the handlers and source metadata needed by generated registration.
	calls []routeCall
}

// routeCall describes one route before the package prefix is applied.
type routeCall struct {
	// method is the annotation's verb name.
	method string
	// path is the annotation path, then the complete prefixed path.
	path string
	// pkg is empty for the main package, otherwise its import path.
	pkg string
	// name identifies the annotated declared function.
	name string
	// paramNames preserves all source input slots.
	paramNames []string
	doc        *routeDoc
}

// applyGroups expands prefixes after all files in each package have been read.
// Keep the original segments. The application validates the complete path.
func (r *routeSet) applyGroups(groups map[string]packageGroup) {
	for i := range r.calls {
		call := &r.calls[i]
		if prefix := groups[call.pkg].path; prefix != "" {
			call.path = strings.TrimRight(prefix, "/") + "/" + strings.TrimLeft(call.path, "/")
		}
	}
}
