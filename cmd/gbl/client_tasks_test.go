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
	"strings"
	"testing"

	"github.com/gblgo/cli/cmd/gbl/internal/overlay"
)

// Use minimal dependency signatures to type-check both sides of the rewrite
// without requiring gbl or the host's compiled packages in the CLI module.
type taskImports map[string]*types.Package

func (m taskImports) Import(path string) (*types.Package, error) {
	if p := m[path]; p != nil {
		return p, nil
	}
	return nil, fmt.Errorf("unexpected import %s", path)
}

func testTaskRewrite(t *testing.T, src string) (string, error) {
	t.Helper()
	fs := token.NewFileSet()
	imports := taskImports{}
	for path, stub := range map[string]string{
		"sync": `package sync
type WaitGroup struct{}
func (*WaitGroup) Go(func())`,
		framework + "/requestscope": `package requestscope
type Snapshot struct{}
func Capture() Snapshot
func (Snapshot) Run(func())
func Wrap(func()) func()
func WrapErr(func() error) func() error`,
	} {
		tree, err := parser.ParseFile(fs, path+".go", stub, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		p, err := new(types.Config).Check(path, fs, []*ast.File{tree}, nil)
		if err != nil {
			t.Fatal(err)
		}
		imports[path] = p
	}
	cfg := types.Config{Importer: imports}
	parse := func(source string) *ast.File {
		tree, err := parser.ParseFile(fs, "main.go", source, parser.ParseComments|parser.SkipObjectResolution)
		if err == nil {
			_, err = cfg.Check("example", fs, []*ast.File{tree}, nil)
		}
		if err != nil {
			t.Fatalf("%v\n%s", err, source)
		}
		return tree
	}
	tree := parse(src)
	file := &launchFile{path: "main.go", src: []byte(src), tree: tree, tokens: fs.File(tree.Pos())}
	file.collect()
	pkg := launchPackage{path: "example", files: []*launchFile{file}}
	pkg.check(fs, imports)
	tasks := make(taskIndex)
	if err := pkg.indexTasks(fs, tasks); err != nil {
		return "", err
	}
	out := make(overlay.Sources)
	if err := pkg.rewrite(fs, tasks, out); err != nil {
		return "", err
	}
	result := string(out[file.path])
	parse(result)
	return result, nil
}

func TestTaskPropagation(t *testing.T) {
	got, err := testTaskRewrite(t, `package example
import "sync"
var gblScope int
type Pool struct{ jobs chan func() }
func (p *Pool) Submit(job func()) bool { p.jobs <- job; return true }
// @Async
func enqueue(q chan func() error, job func() error) { q <- job }
// @Worker
func worker() {}
func consume(q chan func()) { for job := range q { job() } }
func send[T any](v T, labels ...string) error { return nil }
func start(q chan func(), job func(), wg *sync.WaitGroup) {
	dispatch := wg.Go
	dispatch(job)
	wg.Go(worker)
	go func(){ defer println(); consume(q) }()
	go send(42, "ok")
	go send(17)
	q <- job
}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"job=gblScope1.Wrap(job);", "job=gblScope1.WrapErr(job);",
		"p.jobs <- job", "q <- job", "dispatch(gblScope1.Wrap(job))",
		"wg.Go(worker)", "go func(){ defer println(); consume(q) }()",
		"go gblLaunch(send[int])(42,", "q <- gblScope1.Wrap(job)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Count(got, "func gblLaunch") != 1 {
		t.Errorf("expected one shared adapter:\n%s", got)
	}
}

func TestInvalidTaskDirectives(t *testing.T) {
	for src, want := range map[string]string{
		"// @Async\nfunc f(x int) {}":       "named func()",
		"// @Async\nfunc f(x, y func()) {}": "exactly one",
		"// @Worker(1)\nfunc f() {}":        "takes no arguments",
		"// @async\nfunc f(fn func()) {}":   "case-sensitive",
	} {
		if _, err := testTaskRewrite(t, "package example\n"+src); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", src, err)
		}
	}
}

func TestShadowedScopeImport(t *testing.T) {
	for _, tc := range []struct{ alias, capture, param string }{
		{"rs", "rs.Capture", "rs"},
		{"", "requestscope.Capture", "requestscope"},
		{".", "Capture", "Wrap"},
		{"fn", "fn.Capture", "task"},
		{"T0", "T0.Capture", "task"},
	} {
		src := fmt.Sprintf(`package example
import %s "github.com/gblgo/gbl/requestscope"
var capture = %s
func start(%s func()) { go %[3]s(); go send(1) }
func send(n int) {}`, tc.alias, tc.capture, tc.param)
		if _, err := testTaskRewrite(t, src); err != nil {
			t.Fatal(err)
		}
	}
}
