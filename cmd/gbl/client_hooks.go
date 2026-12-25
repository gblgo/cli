// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/token"
	"slices"
)

type requestHook struct {
	pkg, name, service string
	pos                token.Position
}

func (d *discovery) registerBeforeRequest(file *ast.File, fn *ast.FuncDecl, pkg string, a directive) error {
	hook := requestHook{pkg: pkg, name: fn.Name.Name, pos: a.pos}
	if a.args != "" {
		service, err := a.serviceName()
		if err != nil {
			return err
		}
		hook.service = service
	}
	imports, err := importsOf(file)
	if err != nil {
		return err
	}
	params, results := fn.Type.Params, fn.Type.Results
	if params.NumFields() == 2 && len(params.List) == 2 && results.NumFields() == 1 &&
		isIdent(ast.Unparen(results.List[0].Type), "error") && imports.matches(params.List[0].Type, "net/http", "Header") {
		if ptr, ok := ast.Unparen(params.List[1].Type).(*ast.StarExpr); ok && imports.matches(ptr.X, clientRuntime, "Request") {
			d.before = append(d.before, hook)
			return nil
		}
	}
	return fmt.Errorf("%s: @BeforeRequest requires func(http.Header, *client.Request) error", a.pos)
}

// Resolve hooks at build time. Global hooks precede service hooks, with
// stable source order in each group regardless of go list traversal.
func (d *discovery) bindRequestHooks() error {
	slices.SortFunc(d.before, func(a, b requestHook) int {
		return cmp.Or(cmp.Compare(a.service, b.service), cmp.Compare(a.pkg, b.pkg),
			cmp.Compare(a.pos.Filename, b.pos.Filename), cmp.Compare(a.pos.Offset, b.pos.Offset))
	})
	for _, h := range d.before {
		matched := false
		for i := range d.clients {
			c := &d.clients[i]
			if h.service == "" || h.service == c.service {
				c.before = append(c.before, h)
				matched = true
			}
		}
		if !matched && h.service != "" {
			return fmt.Errorf("%s: @BeforeRequest has no matching @Client for %q", h.pos, h.service)
		}
	}
	return nil
}
