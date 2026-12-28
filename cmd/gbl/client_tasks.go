// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

// Imported declarations and their source have different go/types objects.
// Match the defining package, receiver and function, including generic methods.
type taskTarget struct{ pkg, recv, name string }
type taskIndex map[taskTarget]string

func targetOf(fn *types.Func) taskTarget {
	if fn == nil || fn.Pkg() == nil {
		return taskTarget{}
	}
	fn = fn.Origin()
	target := taskTarget{pkg: fn.Pkg().Path(), name: fn.Name()}
	if recv := fn.Signature().Recv(); recv != nil {
		t := types.Unalias(recv.Type())
		if ptr, ok := t.(*types.Pointer); ok {
			t = types.Unalias(ptr.Elem())
		}
		if named, ok := t.(*types.Named); ok {
			target.recv = named.Obj().Name()
		}
	}
	return target
}

func isTaskDirective(name string) bool {
	return name == asyncDirective || name == workerDirective
}

func callbackName(name string) bool {
	switch name {
	case "Go", "AfterFunc", "Submit", "TryGo":
		return true
	}
	return false
}

// Resolve local method values such as submit := p.Submit at the point of
// invocation. An assignment or an escaped address invalidates the inference.
func (file *launchFile) indexAliases(info *types.Info) {
	aliases := make(map[types.Object]ast.Expr)
	var calls []*ast.CallExpr
	invalidate := func(x ast.Expr) {
		if id, ok := ast.Unparen(x).(*ast.Ident); ok {
			delete(aliases, info.Uses[id])
		}
	}
	ast.Inspect(file.tree, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			for i, lhs := range x.Lhs {
				invalidate(lhs)
				id, ok := lhs.(*ast.Ident)
				if !ok || x.Tok != token.DEFINE || len(x.Lhs) != len(x.Rhs) {
					continue
				}
				obj := info.Defs[id]
				if obj == nil {
					continue
				}
				rhs := ast.Unparen(x.Rhs[i])
				_, literal := rhs.(*ast.FuncLit)
				_, named := info.Uses[calleeId(rhs)].(*types.Func)
				if literal || named {
					aliases[obj] = rhs
				}
			}
		case *ast.UnaryExpr:
			if x.Op == token.AND {
				invalidate(x.X)
			}
		case *ast.RangeStmt:
			invalidate(x.Key)
			invalidate(x.Value)
		case *ast.CallExpr:
			if id, ok := ast.Unparen(x.Fun).(*ast.Ident); ok && !callbackName(id.Name) && aliases[info.Uses[id]] != nil {
				calls = append(calls, x)
			}
		}
		return true
	})
	file.aliases = aliases
	for _, c := range calls {
		if id := calleeId(file.resolve(info, c.Fun)); id != nil && callbackName(id.Name) {
			file.callbacks = append(file.callbacks, c)
		}
	}
}

func (file *launchFile) resolve(info *types.Info, expr ast.Expr) ast.Expr {
	if id, ok := ast.Unparen(expr).(*ast.Ident); ok {
		if target := file.aliases[info.Uses[id]]; target != nil {
			return target
		}
	}
	return ast.Unparen(expr)
}

func taskComment(doc *ast.CommentGroup) *ast.Comment {
	if doc != nil {
		for _, c := range doc.List {
			parts := annotation.FindStringSubmatch(c.Text)
			if parts != nil && (strings.EqualFold(parts[1], asyncDirective) || strings.EqualFold(parts[1], workerDirective)) {
				return c
			}
		}
	}
	return nil
}

func validateTaskDirective(fn *ast.FuncDecl, a directive) error {
	if a.args != "" || fn.Body == nil || fn.Name.Name == "_" || fn.Name.Name == "init" || fn.Name.Name == "main" {
		return fmt.Errorf("%s: @%s takes no arguments and requires a function or method with a body", a.pos, a.name)
	}
	return nil
}

type taskBinding struct {
	at    token.Pos
	param *types.Var
	wrap  string
}

// Only zero-argument tasks can be bound by these adapters. In particular,
// unrelated Submit methods accepting arbitrary payloads are left alone.
func taskWrapper(t types.Type) string {
	if t == nil {
		return ""
	}
	sig, ok := t.Underlying().(*types.Signature)
	if !ok || sig.Params().Len() != 0 {
		return ""
	}
	switch sig.Results().Len() {
	case 0:
		return "Wrap"
	case 1:
		if types.Identical(sig.Results().At(0).Type(), types.Universe.Lookup("error").Type()) {
			return "WrapErr"
		}
	}
	return ""
}

func taskChannel(t types.Type) string {
	if t != nil {
		if ch, ok := t.Underlying().(*types.Chan); ok {
			return taskWrapper(ch.Elem())
		}
	}
	return ""
}

// Recognize the Submit(task) convention for both concrete and interface
// methods. A package-level helper can opt in with @Async.
func submitWrapper(fn *types.Func) string {
	if fn.Name() != "Submit" {
		return ""
	}
	sig := fn.Signature()
	if sig.Recv() == nil {
		switch fn.Pkg().Path() {
		case "github.com/panjf2000/ants/v2", "github.com/panjf2000/ants":
		default:
			return ""
		}
	}
	if sig.Params().Len() != 1 || sig.Results().Len() > 1 {
		return ""
	}
	if sig.Results().Len() == 1 {
		t := sig.Results().At(0).Type()
		if !types.Identical(t, types.Universe.Lookup("error").Type()) && !types.Identical(t, types.Typ[types.Bool]) {
			return ""
		}
	}
	return taskWrapper(sig.Params().At(0).Type())
}

func (p launchPackage) indexTasks(fs *token.FileSet, tasks taskIndex) error {
	for _, file := range p.files {
		for _, decl := range file.tree.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			obj, _ := p.info.Defs[fn.Name].(*types.Func)
			if obj == nil {
				continue
			}
			var a directive
			if comment := taskComment(fn.Doc); comment != nil {
				var err error
				a, err = parseDirective(fs, comment)
				if err != nil {
					return err
				}
				if err = validateTaskDirective(fn, a); err != nil {
					return err
				}
			}
			key := targetOf(obj)
			if a.name == workerDirective || a.name == "" && workerLoop(p.info, fn.Body) {
				tasks[key] = workerDirective
				continue
			}
			if a.name != asyncDirective && submitWrapper(obj) == "" {
				continue
			}
			// Bind at the entry of local submitters. Calls through method
			// values, interfaces or aliases still execute the same prologue.
			params := obj.Signature().Params()
			b := taskBinding{at: fn.Body.Lbrace + 1}
			for i := range params.Len() {
				param := params.At(i)
				if wrap := taskWrapper(param.Type()); wrap != "" {
					if b.param != nil {
						return fmt.Errorf("%s: @Async requires exactly one task parameter", a.pos)
					}
					b.param, b.wrap = param, wrap
				}
			}
			if b.param == nil || b.param.Name() == "" || b.param.Name() == "_" {
				if a.name == asyncDirective {
					return fmt.Errorf("%s: @Async requires a named func() or func() error parameter", a.pos)
				}
				continue
			}
			file.bindings = append(file.bindings, b)
			tasks[key] = asyncDirective
		}
	}
	return nil
}

// A dedicated consumer repeatedly receives functions, unlike a handler
// awaiting a single callback. Ignore loops belonging to nested functions.
func workerLoop(info *types.Info, body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if found {
			return false
		}
		switch x := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.RangeStmt:
			found = taskChannel(info.TypeOf(x.X)) != ""
		case *ast.ForStmt:
			if x.Cond != nil {
				return true
			}
			ast.Inspect(x.Body, func(n ast.Node) bool {
				switch y := n.(type) {
				case *ast.FuncLit:
					return false
				case *ast.UnaryExpr:
					if y.Op == token.ARROW && taskChannel(info.TypeOf(y.X)) != "" {
						found = true
					}
				}
				return !found
			})
			return false
		}
		return !found
	})
	return found
}

func (r *launchEditor) isWorker(fun ast.Expr) bool {
	base := r.resolve(r.info, fun)
	switch x := base.(type) {
	case *ast.FuncLit:
		if workerLoop(r.info, x.Body) {
			return true
		}
		// A common worker launch defers wg.Done and delegates to a named
		// consumer. Do not detach closures containing other business work.
		stmts := x.Body.List
		for len(stmts) > 1 {
			if _, ok := stmts[0].(*ast.DeferStmt); !ok {
				return false
			}
			stmts = stmts[1:]
		}
		if len(stmts) == 1 {
			if stmt, ok := stmts[0].(*ast.ExprStmt); ok {
				if call, ok := stmt.X.(*ast.CallExpr); ok {
					return r.isWorker(call.Fun)
				}
			}
		}
		return false
	case *ast.IndexExpr:
		base = x.X
	case *ast.IndexListExpr:
		base = x.X
	}
	fn, _ := r.info.Uses[calleeId(base)].(*types.Func)
	return fn != nil && r.tasks[targetOf(fn)] == workerDirective
}

func (r *launchEditor) bindTasks() {
	for _, b := range r.bindings {
		name := b.param.Name()
		r.insert(b.at, fmt.Sprintf(" %s=%s%s(%s);", name, r.scope(), b.wrap, name))
	}
}

func (r *launchEditor) captureTask(arg ast.Expr, wrap string) {
	// Avoid rebinding a submitter's task at a subsequent queue send.
	if id, ok := ast.Unparen(arg).(*ast.Ident); ok {
		for _, b := range r.bindings {
			if r.info.Uses[id] == b.param {
				return
			}
		}
	}
	if call, ok := ast.Unparen(arg).(*ast.CallExpr); ok {
		if fn, ok := r.info.Uses[calleeId(call.Fun)].(*types.Func); ok && fn.Pkg() != nil && fn.Pkg().Path() == framework+"/requestscope" && fn.Name() == wrap {
			return
		}
	}
	r.insert(arg.Pos(), r.scope()+wrap+"(")
	r.insert(arg.End(), ")")
}

func (r *launchEditor) wrapCallback(call *ast.CallExpr) {
	fn, ok := r.info.Uses[calleeId(r.resolve(r.info, call.Fun))].(*types.Func)
	if !ok || fn.Pkg() == nil || len(call.Args) == 0 {
		return
	}
	key := targetOf(fn)
	if r.tasks[key] == asyncDirective {
		return
	}
	// A method expression includes an explicit receiver. Never mistake a
	// multi-result argument for the callback itself.
	sig := launchSignature(r.info.TypeOf(call.Fun))
	if sig == nil || len(call.Args) != sig.Params().Len() {
		return
	}
	arg := call.Args[len(call.Args)-1]
	var wrap string
	switch {
	case key.pkg == "sync" && key.recv == "WaitGroup" && key.name == "Go":
		if r.isWorker(arg) {
			return
		}
		wrap = "Wrap"
	case (key.pkg == "time" || key.pkg == "context") && key.name == "AfterFunc":
		wrap = "Wrap"
	case key.pkg == "golang.org/x/sync/errgroup" && key.recv == "Group" && (key.name == "Go" || key.name == "TryGo"):
		if r.isWorker(arg) {
			return
		}
		wrap = "WrapErr"
	default:
		wrap = submitWrapper(fn)
	}
	if wrap != "" {
		r.captureTask(arg, wrap)
	}
}
