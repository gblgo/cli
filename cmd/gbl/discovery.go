// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"

	"github.com/gblgo/cli/cmd/gbl/internal/cli"
	"github.com/gblgo/cli/cmd/gbl/internal/overlay"
)

const (
	mainName       = "main"
	allPackages    = "./..."
	goFileSuffix   = ".go"
	testFileSuffix = "_test" + goFileSuffix
)

// sourcePackage carries active-file and package metadata returned by the Go tool.
type sourcePackage struct {
	// Dir is the package's absolute source directory reported by go list.
	Dir string
	// ImportPath identifies the package for generated imports and import eligibility checks.
	ImportPath string
	// Name is the package declaration name used to distinguish main packages.
	Name string
	// GoFiles lists active Go source files without cgo or internal test files.
	GoFiles []string
	// CgoFiles lists active Go source files that import C.
	CgoFiles []string
	// TestGoFiles lists internal test files used to reserve names for test builds.
	TestGoFiles []string
	// Module identifies the module that owns this package.
	Module struct {
		// Path is the owning module's import path used to limit discovery to that module.
		Path string
		// GoMod identifies the active module file for annotation-only consumers.
		GoMod string
	}
	// Error holds a package-loading failure reported by go list.
	Error *struct {
		// Err is the package-loading error message returned to the caller.
		Err string
	}
}

// activeFiles keeps the order reported by go list without extending its slices.
func (pkg sourcePackage) activeFiles(test bool) []string {
	var tests []string
	if test {
		tests = pkg.TestGoFiles
	}
	if len(pkg.CgoFiles) == 0 && len(tests) == 0 {
		return pkg.GoFiles
	}
	return slices.Concat(pkg.GoFiles, pkg.CgoFiles, tests)
}

// listPackages streams one record at a time. Close the pipe before waiting
// on early returns, including when an annotation error stops discovery.
func listPackages(flags, targets []string, visit func(sourcePackage) error) error {
	args := append([]string{"list", "-find", "-e", "-json=Dir,ImportPath,Name,GoFiles,CgoFiles,TestGoFiles,Module,Error"}, flags...)
	return streamPackages(append(args, targets...), visit)
}

func streamPackages[T any](args []string, visit func(T) error) error {
	cmd := exec.Command(cli.GoTool, args...)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		_ = out.Close()
		return err
	}
	dec := json.NewDecoder(out)
	for {
		var pkg T
		err = dec.Decode(&pkg)
		if errors.Is(err, io.EOF) {
			return cmd.Wait()
		}
		if err == nil {
			err = visit(pkg)
		}
		if err != nil {
			// Closing the pipe may cause a secondary broken-pipe error.
			// Preserve the original decoding or annotation diagnostic.
			_ = out.Close()
			_ = cmd.Wait()
			return err
		}
	}
}

// checkMainPackage validates the active entry point before init writes editor settings. A package may have zero routes.
func checkMainPackage(pkg sourcePackage) error {
	if pkg.Error != nil {
		return errors.New(pkg.Error.Err)
	}
	if pkg.Name != mainName {
		return errors.New("run init in the application's main package")
	}
	found := false
	for _, name := range pkg.activeFiles(false) {
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(pkg.Dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Name.Name != mainName {
				continue
			}
			if found || !isMainFunction(fn) {
				return errors.New("init requires exactly one func main() with no parameters or results")
			}
			found = true
		}
	}
	if !found {
		return errors.New("init requires func main() in an active non-test file")
	}
	return nil
}

// isMainFunction checks the entry signature required by init.
func isMainFunction(fn *ast.FuncDecl) bool {
	return fn.Name.Name == mainName && fn.Recv == nil && fn.Body != nil &&
		fn.Type.TypeParams == nil && fn.Type.Params.NumFields() == 0 && fn.Type.Results.NumFields() == 0
}

// discovery holds the application root and declarations for one invocation.
// Only discovered calls and reserved names are needed to generate source.
type discovery struct {
	// root is the entry package that determines the module and scan origin.
	root       sourcePackage
	flags      []string
	packages   []sourcePackage
	signatures *signatureResolver
	// routes collects route declarations for generated registration.
	routes routeSet
	// clients contains outbound interfaces, independent of inbound route groups.
	clients         []clientDecl
	consumers       []consumerDecl
	rocket          rocketImports
	databaseSources overlay.Sources
	// Import packages whose only entry point is a TCC action registration.
	tccPackages map[string]bool
	// before lists request hooks selected by the same scan as the clients.
	before []requestHook
	trace  bool
	// groups maps each package to its independently declared route prefix.
	groups map[string]packageGroup
	// reserved records existing identifiers that generated import aliases must avoid.
	reserved map[string]bool
}

// discover lists active packages and renders the route table for a main package.
func discover(flags []string, test bool, sources ...overlay.Sources) ([]byte, error) {
	d := discovery{flags: flags}
	// List the entry package first so every descendant uses the same module boundary.
	if err := listPackages(flags, []string{".", allPackages}, func(pkg sourcePackage) error {
		d.packages = append(d.packages, pkg)
		if d.root.Dir == "" {
			return d.scanMain(pkg, test)
		}
		return d.scanPackage(pkg)
	}); err != nil {
		return nil, err
	}
	if d.root.Name != mainName {
		return nil, nil
	}
	d.routes.applyGroups(d.groups)
	if err := d.bindRequestHooks(); err != nil {
		return nil, err
	}
	if len(sources) > 0 {
		for path, data := range d.databaseSources {
			sources[0][path] = data
		}
	}
	if (len(d.before) > 0 || d.trace) && len(d.clients) > 0 && len(d.routes.calls) > 0 && len(sources) > 0 {
		if err := d.scopeLaunches(flags, test, sources[0]); err != nil {
			return nil, err
		}
	}
	runtime := rocketRuntime
	if len(d.consumers) != 0 {
		var err error
		runtime, err = d.rocket.resolve(d.root.Module.GoMod)
		if err != nil {
			return nil, fmt.Errorf("%s: @Consumer: %w", d.consumers[0].pos, err)
		}
	}
	return renderApplication(d.routes.calls, d.reserved, d.consumers, d.clients, d.tccPackages, runtime)
}

// scanMain records the root package and scans its active main-package source files.
func (d *discovery) scanMain(pkg sourcePackage, test bool) error {
	if pkg.Error != nil {
		return errors.New(pkg.Error.Err)
	}
	d.root = pkg
	if pkg.Name != mainName {
		return nil
	}
	d.signatures = &signatureResolver{pkg: pkg, flags: d.flags}
	for _, file := range pkg.activeFiles(test) {
		if err := d.scanFile(filepath.Join(pkg.Dir, file), ""); err != nil {
			return err
		}
	}
	return nil
}

// scanPackage discovers every active file in an importable application subpackage.
func (d *discovery) scanPackage(pkg sourcePackage) error {
	if d.root.Name != mainName || pkg.Name == mainName || pkg.Dir == "" || pkg.Module.Path != d.root.Module.Path {
		return nil
	}
	dir, err := filepath.Rel(d.root.Dir, pkg.Dir)
	if err != nil {
		return err
	}
	if !filepath.IsLocal(dir) || dir == "." || !canImport(d.root.ImportPath, pkg.ImportPath) {
		return nil
	}
	files := pkg.activeFiles(false)
	if len(files) == 0 {
		return nil
	}
	if pkg.Error != nil {
		return errors.New(pkg.Error.Err)
	}
	d.signatures = &signatureResolver{pkg: pkg, flags: d.flags}
	for _, file := range files {
		if err := d.scanFile(filepath.Join(pkg.Dir, file), pkg.ImportPath); err != nil {
			return err
		}
	}
	return nil
}

// scanFile parses an active source file for routes, package prefixes and reserved names.
func (d *discovery) scanFile(file, pkg string) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	return d.parseSource(file, pkg, data)
}
