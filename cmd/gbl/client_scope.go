// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/gblgo/cli/cmd/gbl/internal/overlay"
)

type launchPackage struct {
	path  string
	files []*launchFile
	pkg   *types.Package
	info  *types.Info
	names map[string]bool
}

type launchFile struct {
	path          string
	src           []byte
	tree          *ast.File
	tokens        *token.File
	launches      []*ast.CallExpr
	callbacks     []*ast.CallExpr
	sends         []*ast.SendStmt
	bindings      []taskBinding
	aliases       map[types.Object]ast.Expr
	taskCandidate bool
}

// scopeLaunches visits async boundaries in the application and its same-module helpers.
// No route, business function or client call graph is needed. The Go tool
// still selects files according to the target platform and build tags.
func (d *discovery) scopeLaunches(flags []string, test bool, out overlay.Sources) error {
	fs := token.NewFileSet()
	var packages []launchPackage
	var imports []string
	err := listPackages(flags, []string{allPackages}, func(p sourcePackage) error {
		if p.Dir == "" || p.Module.Path != d.root.Module.Path || p.Name == mainName && p.Dir != d.root.Dir {
			return nil
		}
		pkg := launchPackage{path: p.ImportPath}
		needed := false
		for _, base := range p.activeFiles(test && p.Dir == d.root.Dir) {
			path := filepath.Join(p.Dir, base)
			src, ok := out[path]
			if !ok {
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				src = data
			}
			tree, err := parser.ParseFile(fs, path, src, parser.SkipObjectResolution|parser.ParseComments)
			if err != nil {
				return err
			}
			file := &launchFile{path: path, src: src, tree: tree, tokens: fs.File(tree.Pos())}
			file.collect()
			needed = needed || file.taskCandidate || len(file.launches)+len(file.callbacks)+len(file.sends) != 0
			pkg.files = append(pkg.files, file)
		}
		if needed {
			packages = append(packages, pkg)
			for _, file := range pkg.files {
				for _, spec := range file.tree.Imports {
					if path, _ := strconv.Unquote(spec.Path.Value); path != "C" && path != "unsafe" {
						imports = append(imports, path)
					}
				}
			}
		}
		return nil
	})
	if err != nil || len(packages) == 0 {
		return err
	}
	imp, err := launchImporter(fs, flags, imports)
	if err != nil {
		return err
	}
	// Collect declarations first. The submitter and the worker launch may
	// belong to different files or different packages in the same module.
	tasks := make(taskIndex)
	for i := range packages {
		p := &packages[i]
		p.check(fs, imp)
		if err := p.indexTasks(fs, tasks); err != nil {
			return err
		}
	}
	for _, pkg := range packages {
		if err := pkg.rewrite(fs, tasks, out); err != nil {
			return err
		}
	}
	return nil
}

func (file *launchFile) collect() {
	ast.Inspect(file.tree, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.GoStmt:
			file.launches = append(file.launches, n.Call)
		case *ast.FuncDecl:
			if n.Name.Name == "Submit" || taskComment(n.Doc) != nil {
				file.taskCandidate = true
			}
		case *ast.RangeStmt:
			if n.Value == nil && n.Key != nil {
				file.taskCandidate = true
			}
		case *ast.UnaryExpr:
			if n.Op == token.ARROW {
				file.taskCandidate = true
			}
		case *ast.SendStmt:
			file.sends = append(file.sends, n)
		case *ast.SelectorExpr:
			// A method value can be saved before any request is active.
			if callbackName(n.Sel.Name) {
				file.taskCandidate = true
			}
		case *ast.CallExpr:
			if id := calleeId(n.Fun); id != nil && callbackName(id.Name) {
				file.callbacks = append(file.callbacks, n)
			}
		}
		return true
	})
}

func calleeId(expr ast.Expr) *ast.Ident {
	switch x := ast.Unparen(expr).(type) {
	case *ast.Ident:
		return x
	case *ast.SelectorExpr:
		return x.Sel
	}
	return nil
}

// Use the selected toolchain's cached export data. This also resolves method
// values on imported types, aliases, and functions returned by dependencies.
func launchImporter(fs *token.FileSet, flags, paths []string) (types.Importer, error) {
	exports := make(map[string]string)
	if len(paths) != 0 {
		slices.Sort(paths)
		args := append([]string{"list", "-e", "-deps", "-export", "-json=ImportPath,Export"}, flags...)
		args = append(args, "--")
		err := streamPackages(append(args, slices.Compact(paths)...), func(p struct{ ImportPath, Export string }) error {
			if p.Export != "" {
				exports[p.ImportPath] = p.Export
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return importer.ForCompiler(fs, "gc", func(path string) (io.ReadCloser, error) {
		if name := exports[path]; name != "" {
			return os.Open(name)
		}
		return nil, fmt.Errorf("no export data for %s", path)
	}), nil
}

func (p *launchPackage) check(fs *token.FileSet, imp types.Importer) {
	trees := make([]*ast.File, len(p.files))
	names := make(map[string]bool)
	for i, file := range p.files {
		trees[i] = file.tree
		ast.Inspect(file.tree, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				names[id.Name] = true
			}
			return true
		})
	}
	info := &types.Info{
		Types:     make(map[ast.Expr]types.TypeAndValue),
		Uses:      make(map[*ast.Ident]types.Object),
		Defs:      make(map[*ast.Ident]types.Object),
		Instances: make(map[*ast.Ident]types.Instance),
	}
	// Leave unrelated diagnostics (including symbols added by an overlay) to
	// go build. Never silently skip an unresolved goroutine launch.
	cfg := types.Config{Importer: imp, FakeImportC: true, Error: func(error) {}}
	p.pkg, _ = cfg.Check(p.path, fs, trees, info)
	p.names, p.info = names, info
}

func (p launchPackage) rewrite(fs *token.FileSet, tasks taskIndex, out overlay.Sources) error {
	for _, file := range p.files {
		file.indexAliases(p.info)
		r := launchEditor{launchFile: file, names: p.names, pkg: p.pkg, info: p.info, tasks: tasks}
		r.bindTasks()
		for _, call := range file.launches {
			if err := r.wrapLaunch(call); err != nil {
				return fmt.Errorf("%s: %w", fs.Position(call.Pos()), err)
			}
		}
		for _, call := range file.callbacks {
			r.wrapCallback(call)
		}
		for _, send := range file.sends {
			if kind := taskChannel(p.info.TypeOf(send.Chan)); kind != "" {
				r.captureTask(send.Value, kind)
			}
		}
		if len(r.edits) != 0 {
			src, err := r.render()
			if err != nil {
				return err
			}
			out[file.path] = src
		}
	}
	return nil
}
