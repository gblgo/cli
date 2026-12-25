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
)

type scopeEdit struct {
	start, end token.Pos
	text       string
}

func (f *scopeFile) text(start, end token.Pos) string {
	return string(f.src[f.tokens.Offset(start):f.tokens.Offset(end)])
}

func (f *scopeFile) rewrite(start, end token.Pos, edits []scopeEdit) ([]byte, error) {
	slices.SortStableFunc(edits, func(a, b scopeEdit) int { return int(a.start - b.start) })
	var buf bytes.Buffer
	for _, e := range edits {
		if e.start < start || e.end > end {
			return nil, fmt.Errorf("%s: overlapping client bindings", f.path)
		}
		buf.WriteString(f.text(start, e.start))
		buf.WriteString(e.text)
		start = e.end
	}
	buf.WriteString(f.text(start, end))
	return buf.Bytes(), nil
}

func (fn *scopeFunc) emit() error {
	if fn.emitted {
		return nil
	}
	fn.emitted = true
	file, decl := fn.file, fn.decl
	h := "gblRequestHeaders"
	for bytes.Contains(file.src, []byte(h)) {
		h += "x"
	}
	http, err := file.qualify("net/http")
	if err != nil {
		return err
	}
	start := decl.Type.Params.Opening + 1
	edits := []scopeEdit{
		{decl.Name.Pos(), decl.Name.End(), "GBLScoped_" + decl.Name.Name},
		{start, start, h + " " + http + "Header,"},
	}
	for i, p := range decl.Type.Params.List {
		if len(p.Names) == 0 {
			edits = append(edits, scopeEdit{p.Pos(), p.Pos(), fmt.Sprintf("gblArg%d ", i)})
		}
	}
	if len(fn.clients) > 0 && !file.bound {
		file.bound = true
		// Keep the binding protocol private to generated code. Test doubles
		// that only implement the application's interface pass through.
		fmt.Fprintf(&file.generated, `
func %s[T any](headers %sHeader, target T) T {
	if headers != nil {
		if client, ok := any(target).(interface{ GBLWithHeaders(%sHeader) any }); ok {
			return client.GBLWithHeaders(headers).(T)
		}
	}
	return target
}
`, file.binding, http, http)
	}
	for _, e := range fn.clients {
		expr := file.text(e.Pos(), e.End())
		edits = append(edits, scopeEdit{e.Pos(), e.End(), file.binding + "(" + h + "," + expr + ")"})
	}
	// Keep generated output deterministic even when several helpers are shared.
	calls := make([]*ast.CallExpr, 0, len(fn.calls))
	for call, child := range fn.calls {
		if child.scoped {
			calls = append(calls, call)
		}
	}
	slices.SortFunc(calls, func(a, b *ast.CallExpr) int { return int(a.Pos() - b.Pos()) })
	for _, call := range calls {
		child := fn.calls[call]
		if err := child.emit(); err != nil {
			return err
		}
		target := scopeIdent(scopeCallee(call.Fun)).Pos()
		edits = append(edits, scopeEdit{target, target, "GBLScoped_"}, scopeEdit{call.Lparen + 1, call.Lparen + 1, h + ","})
	}
	data, err := file.rewrite(decl.Pos(), decl.End(), edits)
	if err != nil {
		return err
	}
	fmt.Fprintf(&file.generated, "\n//line %s:%d\n%s\n", file.path, file.tokens.Line(decl.Pos()), data)
	return nil
}
