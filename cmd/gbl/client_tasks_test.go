// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gblgo/cli/cmd/gbl/internal/overlay"
)

// Use the production discovery and overlay on an isolated module. The small
// scope stand-in records capture and restoration with a single serial worker.
// The worker starts after all submissions, so execution never overlaps them.
func TestPoolBoundaries(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	write := func(name, src string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", `module github.com/gblgo

go 1.27
require (
	golang.org/x/sync v0.0.0
	github.com/panjf2000/ants/v2 v2.0.0
)
replace golang.org/x/sync => ./sync
replace github.com/panjf2000/ants/v2 => ./ants
`)
	write("gbl/requestscope/scope.go", `package requestscope
var Header string
type Snapshot string
func Capture()Snapshot{return Snapshot(Current())}
func(h Snapshot)Run(f func()){Run(string(h),f)}
func Current()string{return Header}
func Run(h string,f func()) {old:=Header;Header=h;defer func(){Header=old}();f()}
func Wrap(f func())func(){if f==nil{return nil};h:=Current();return func(){ Run(h,f) }}
func WrapErr(f func()error)func()error{h:=Current();return func()(e error){Run(h,func(){e=f()});return}}
`)
	write("ants/go.mod", "module github.com/panjf2000/ants/v2\n\ngo 1.27\n")
	write("ants/pool.go", `package ants
var Job func()
func Submit(f func())error{Job=f;return nil}
type Pool struct{ Job func() }
func(p *Pool) Submit(f func())error{p.Job=f;return nil}
`)
	write("sync/go.mod", "module golang.org/x/sync\n\ngo 1.27\n")
	write("sync/errgroup/group.go", `package errgroup
type Group struct{ Job func()error }
func(g *Group) Go(f func()error){g.Job=f}
func(g *Group) TryGo(f func()error)bool{g.Job=f;return true}
`)
	write("app/pool/pool.go", `package pool
import "github.com/gblgo/gbl/requestscope"
type Pool struct { Queue chan func(); Done chan string }
func (p *Pool) Submit(task func()) { p.Queue<-task }
func (p *Pool) Work() {
	for task:=range p.Queue { task() }
	p.Done<-requestscope.Current()
}
var Held func()error
// @Async
func Enqueue(priority int, task func()error){Held=task}
// @Worker
func Detached(done chan string){done<-requestscope.Current()}
`)
	const src = `package main
import (
	"errors"
	"github.com/gblgo/app/pool"
	"github.com/gblgo/gbl/requestscope"
	ants "github.com/panjf2000/ants/v2"
	"golang.org/x/sync/errgroup"
)
type form struct{}
func (form) Submit(i int)int{return i}
func main(){
	var group errgroup.Group
	var external ants.Pool
	save:=external.Submit
	p:=&pool.Pool{Queue:make(chan func(),4),Done:make(chan string)}
	var seen string
	fn:=func(){seen+=requestscope.Current()}
	failure:=errors.New("task error")
	fail:=func()error{fn();return failure}
	requestscope.Header="B"
	submit:=p.Submit
	submit(fn)
	p.Queue<-fn
	enqueue:=pool.Enqueue
	enqueue(2,fail)
	group.Go(fail)
	first:=group.Job
	if !group.TryGo(fail){panic("lost result")}
	ants.Submit(fn)
	save(fn)
	reassigned:=external.Submit
	reassigned=func(task func())error{return nil}
	reassigned(fn)
	// Reuse the same task and worker across two requests and a background
	// submission. Every submitter leaves its scope before the worker starts.
	requestscope.Header="C"
	p.Submit(fn)
	requestscope.Header=""
	p.Submit(func(){if requestscope.Current()!=""{panic("background inherited a request")}})
	close(p.Queue)
	go p.Work()
	if <-p.Done!=""{panic("worker retained a task")}
	if seen!="BBC"{panic("wrong request on reused worker: "+seen)}
	seen=""
	done:=make(chan string)
	consume:=pool.Detached
	go consume(done)
	if <-done!=""{panic("explicit worker retained a task")}
	requestscope.Header="A"
	if pool.Held()!=failure || first()!=failure || group.Job()!=failure {panic("lost task error")}
	ants.Job()
	external.Job()
	if seen!="BBBBB" || requestscope.Current()!="A" {panic("wrong task scope: "+seen)}
	if (form{}).Submit(42)!=42 {panic("unrelated submit")}
}
func launch(q chan func()){
	go func(){for {select{case f:=<-q:f()}}}()
}
func start(p *pool.Pool, done func()){
	go func(){defer done();p.Work()}()
}
`
	write("app/main.go", src)
	t.Chdir(filepath.Join(dir, "app"))
	rewrite := func() (overlay.Sources, error) {
		t.Helper()
		var d discovery
		d.root.Dir = filepath.Join(dir, "app")
		d.root.Module.Path = "github.com/gblgo"
		out := make(overlay.Sources)
		return out, d.scopeLaunches(nil, false, out)
	}
	out, err := rewrite()
	if err != nil {
		t.Fatal(err)
	}
	edited := string(out[filepath.Join(dir, "app", "main.go")])
	for _, want := range []string{"go p.Work()", "go consume(done)", "go func(){for", "go func(){defer done();p.Work()}", "(form{}).Submit(42)", "WrapErr(fail)", "save(requestscope.Wrap(fn))", "reassigned(fn)"} {
		if !strings.Contains(edited, want) {
			t.Fatalf("missing %q in %s", want, edited)
		}
	}
	if code := out[filepath.Join(dir, "app", "pool", "pool.go")]; bytes.Count(code, []byte("Wrap(")) != 1 || bytes.Count(code, []byte("WrapErr(")) != 1 {
		t.Fatalf("expected one binding per task: %s", code)
	}
	manifest, err := overlay.Write(t.TempDir(), []byte("package main\n"), false, out)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "run", "-overlay="+manifest, ".")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s\n%s", err, output, edited)
	}
	write("app/invalid.go", "package main\n// @Async\nfunc bad(a,b func()){}\n")
	if _, err := rewrite(); err == nil || !strings.Contains(err.Error(), "invalid.go:2") || !strings.Contains(err.Error(), "@Async") {
		t.Fatalf("unexpected diagnostic: %v", err)
	}
}

func TestTaskDirectives(t *testing.T) {
	for _, tc := range []struct {
		decl  string
		valid bool
	}{
		{"// @Async\nfunc (s service) dispatch(task func()){}", true},
		{"// @Worker\nfunc consume(){}", true},
		{"// @Async(1)\nfunc dispatch(task func()){}", false},
		{"// @Async\n// @Worker\nfunc dispatch(task func()){}", false},
		{"// @Async\n// @Get(\"/orders\")\nfunc dispatch(task func()){}", false},
	} {
		var d discovery
		err := d.parseSource("tasks.go", "", []byte("package main\n"+tc.decl+"\n"))
		if (err == nil) != tc.valid || len(d.routes.calls) != 0 {
			t.Errorf("%s: %v", tc.decl, err)
		}
	}
}
