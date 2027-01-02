// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"fmt"
	"go/ast"
	"regexp"
	"slices"
	"strings"
	"time"
)

const seataPath = "github.com/gblgo/cloud-alibaba/seata"

var globalTimeout = regexp.MustCompile(`^\(\s*timeout\s*=\s*"([^"]+)"\s*\)$`)

// Move only the name of the original function. The body, its defer stack,
// parameter types and source lines remain intact for IDE breakpoints.
func (r *databaseEditor) transaction(fn *ast.FuncDecl, a directive, resolver *signatureResolver) error {
	name := fn.Name.Name
	if fn.Recv != nil || fn.Type.TypeParams != nil || fn.Body == nil || name == "init" || name == "_" || (name == mainName && r.tree.Name.Name == mainName) {
		return fmt.Errorf("%s: @%s requires an ordinary non-generic package function", a.pos, a.name)
	}
	var boundary string
	if a.name == "GlobalTransactional" {
		var timeout time.Duration
		if a.args != "" && a.args != "()" {
			m := globalTimeout.FindStringSubmatch(a.args)
			if m == nil {
				return fmt.Errorf("%s: expected @GlobalTransactional(timeout=\"30s\")", a.pos)
			}
			var err error
			timeout, err = time.ParseDuration(m[1])
			if err != nil || timeout < time.Second || timeout > time.Duration(1<<31-1)*time.Millisecond {
				return fmt.Errorf("%s: invalid Seata timeout (1s to 2147483647ms)", a.pos)
			}
		}
		boundary = fmt.Sprintf("%sGlobalTransactional(%q,%d,", r.prefixFor(seataPath, "seata"), name, timeout)
	} else {
		if a.args != "" && a.args != "()" {
			return fmt.Errorf("%s: @Transactional takes no arguments", a.pos)
		}
		boundary = r.prefixFor(ormPath, "gorm") + "Transaction("
	}
	decl, locals := r.wrapperParams(fn.Type.Params)
	var args []string
	for _, f := range fn.Type.Params.List {
		if len(f.Names) == 0 {
			return fmt.Errorf("%s: transaction parameters must be named", a.pos)
		}
		for _, id := range f.Names {
			if id.Name == "_" {
				return fmt.Errorf("%s: transaction parameters must be named", a.pos)
			}
			arg := locals[id.Name]
			if _, ok := f.Type.(*ast.Ellipsis); ok {
				arg += "..."
			}
			args = append(args, arg)
		}
	}
	values, literal := r.results(fn.Type)
	hasError, err := resolver.errorResult(fn, r.tree)
	if err != nil {
		return fmt.Errorf("%s: %w", a.pos, err)
	}
	if hasError && !literal {
		values = values[:len(values)-1]
	}
	if literal && !hasError {
		return fmt.Errorf("%s: shadowed error type in transaction", a.pos)
	}
	prefix := "gblTx_"
	for r.names[prefix+name] {
		prefix += "_"
	}
	r.names[prefix+name] = true
	r.insert(fn.Name.Pos(), prefix)
	call := prefix + name + "(" + strings.Join(args, ",") + ")"
	w := &r.generated
	fmt.Fprintf(w, "func %s%s%s {\n", name, decl, signature(values, hasError))
	var results []string
	for _, typ := range values {
		v := r.unique("gblResult")
		fmt.Fprintf(w, "var %s %s\n", v, typ)
		results = append(results, v)
	}
	e := r.unique("gblErr")
	fmt.Fprintf(w, "%s := %sfunc() error {\n", e, boundary)
	if hasError {
		inner := r.unique("gblFailure")
		fmt.Fprintf(w, "var %s error\n%s = %s\nreturn %s\n", inner, strings.Join(append(slices.Clone(results), inner), ","), call, inner)
		results = append(results, e)
	} else {
		if len(results) > 0 {
			fmt.Fprintf(w, "%s = ", strings.Join(results, ","))
		}
		fmt.Fprintf(w, "%s\nreturn nil\n", call)
	}
	w.WriteString("})\n")
	if !hasError {
		fmt.Fprintf(w, "if %s!=nil {panic(%s)}\n", e, e)
	}
	if len(results) > 0 {
		fmt.Fprintf(w, "return %s\n", strings.Join(results, ","))
	}
	w.WriteString("}\n")
	return nil
}

var tccName = regexp.MustCompile(`^\(\s*"([A-Za-z0-9_.-]+)"\s*\)$`)

// Let the compiler check callback signatures against the adapter interface.
func (r *databaseEditor) tcc(t *ast.TypeSpec, a directive) error {
	match := tccName.FindStringSubmatch(a.args)
	if _, ok := t.Type.(*ast.StructType); !ok || t.Assign.IsValid() || t.TypeParams != nil || match == nil || t.Name.Name == "_" {
		return fmt.Errorf("%s: expected @TCC(\"action.name\") on a non-generic struct", a.pos)
	}
	fmt.Fprintf(&r.generated, "func init(){ %sRegisterTCC(%q, new(%s)) }\n", r.prefixFor(seataPath, "seata"), match[1], t.Name.Name)
	return nil
}
