// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"strconv"
)

// Resolve signatures lazily once per active package. Other files may define
// aliases, and an imported alias can require export data from a dependency.
type signatureResolver struct {
	pkg     sourcePackage
	flags   []string
	checked *types.Package
}

func (r *signatureResolver) errorResult(fn *ast.FuncDecl, file *ast.File) (bool, error) {
	if fn.Type.Results.NumFields() == 0 {
		return false, nil
	}
	if r == nil {
		r = &signatureResolver{}
	}
	if r.checked == nil {
		if err := r.check(file); err != nil {
			return false, err
		}
	}
	name := fn.Name.Name
	obj, _ := r.checked.Scope().Lookup(name).(*types.Func)
	if obj == nil {
		return false, fmt.Errorf("cannot resolve transaction %s", name)
	}
	results := obj.Signature().Results()
	if results.Len() != fn.Type.Results.NumFields() {
		return false, fmt.Errorf("ambiguous transaction %s", name)
	}
	for i := range results.Len() {
		t := types.Unalias(results.At(i).Type())
		if t == types.Typ[types.Invalid] {
			return false, fmt.Errorf("cannot resolve result %d of transaction %s", i+1, name)
		}
		if types.Identical(t, types.Universe.Lookup("error").Type()) {
			if i != results.Len()-1 {
				return false, fmt.Errorf("put the transaction error last")
			}
			return true, nil
		}
	}
	return false, nil
}

func (r *signatureResolver) check(file *ast.File) error {
	fs := token.NewFileSet()
	var files []*ast.File
	var imports []string
	for _, name := range r.pkg.activeFiles(false) {
		f, err := parser.ParseFile(fs, filepath.Join(r.pkg.Dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		files = append(files, f)
	}
	if len(files) == 0 {
		// A standalone parser invocation has no package listing.
		fs.AddFile("input.go", 1, int(file.End()))
		files = []*ast.File{file}
	}
	for _, f := range files {
		for _, spec := range f.Imports {
			if p, err := strconv.Unquote(spec.Path.Value); err == nil && p != "C" && p != "unsafe" {
				imports = append(imports, p)
			}
		}
	}
	imp, err := launchImporter(fs, r.flags, imports)
	if err != nil {
		return err
	}
	// Overlay-only symbols may not exist yet. Fail specifically on unresolved
	// transaction results and leave unrelated diagnostics to the compiler.
	cfg := types.Config{Importer: imp, IgnoreFuncBodies: true, FakeImportC: true, Error: func(error) {}}
	path := r.pkg.ImportPath
	if path == "" {
		path = file.Name.Name
	}
	r.checked, _ = cfg.Check(path, fs, files, nil)
	if r.checked == nil {
		return fmt.Errorf("cannot resolve transaction package %s", path)
	}
	return nil
}
