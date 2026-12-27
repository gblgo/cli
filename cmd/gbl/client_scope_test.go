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

// Compile the real overlay in an isolated module. Small stand-ins keep the CLI
// tests independent of unpublished checkouts of the framework and client.
func TestClientLaunches(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	write := func(name, code string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(code), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module github.com/gblgo\n\ngo 1.27\n")
	write("gbl/gbl.go", `package gbl
type Route struct{ Method, Path string; Handler any; ParamNames []string }
func RegisterRoutes([]Route){}
func EnableClientHeaders(){}
`)
	write("gbl/requestscope/scope.go", `package requestscope
import ("sync/atomic"; "context")
type Snapshot int
func Context() context.Context{return context.Background()}
func Capture()Snapshot{return Snapshot(Current())}
func(h Snapshot)Run(f func()){Run(int(h),f)}
var Wrapped atomic.Int32
func Current() int { return 1 }
func Run(h int,f func()) { Wrapped.Add(int32(h)); f() }
func Wrap(f func()) func(){ h:=Current(); return func(){Run(h,f)} }
`)
	write("cloud/client/call.go", `package client
import ("net/http"; "context")
type Request struct{}
type Call struct {Service,Method,Route string; Path []string; Before []func(http.Header,*Request)error}
func (c Call) Do(context.Context,any)error { return c.Before[0](nil,&Request{}) }
`)
	const source = `package main
import ("net/http"; "github.com/gblgo/cloud/client")
// @Client("users")
type UserClient interface {
	// @Get("/users/{id}")
	GetUser(id int64) (int,error)
}
var users UserClient
var results=make(chan int64,32)
// @BeforeRequest
func before(in http.Header,out *client.Request) error { results <- 1; return nil }
// @Get("/orders/{id}")
func getOrder(id int64) { launch(id) }
func main(){}
`
	write("app/main.go", source)
	const launch = `package main
import ("sync"; "time"; "context")
type job func(int64)
type service int64
func (s service) Run(a int64) { results <- int64(s)+a }
func generic[T ~int64](a T){ results <- int64(a) }
func viaTypeParam[F ~func(int64)](f F, id int64){ go f(id) }
func partial[A,B any](a A,b B){ results <- 1 }
func nilArg(a *int64){if a==nil { results <- 1 }}
func split(a int64)(int64,int64){return a,0}
func pair(a,b int64) { results <- a+b }
func variadic(a int64,b ...int64){results <- a+b[0]}
func launch(id int64) {
	gblLaunch, gblScope := 0,0
	_,_ = gblLaunch,gblScope
	order:=0
	recv:=func()service{order=order*10+1;return 0}
	arg:=func()int64{order=order*10+2;return id}
	go recv().Run(arg())
	if order!=12 {panic("changed receiver or argument evaluation")}
	go users.GetUser(id)
	go func(){ go generic(id) }()
	go generic[int64](id)
	viaTypeParam(generic[int64],id)
	go partial[int64](id,"x")
	go nilArg(nil)
	go pair(split(id))
	go variadic(id,[]int64{0}...)
	var task job = generic[int64]
	go task(id)
	task=nil
	var wg sync.WaitGroup
	wg.Go(func(){ generic(id) })
	time.AfterFunc(0,func(){generic(id)})
	c,cancel:=context.WithCancel(context.Background())
	context.AfterFunc(c,func(){generic(id)})
	cancel()
	go close(make(chan int))
}
`
	write("app/launch.go", launch)
	write("app/main_test.go", `package main
import ("testing"; "github.com/gblgo/gbl/requestscope")
func TestRun(t *testing.T){
	getOrder(1)
	for range 13 {
		if n:=<-results;n!=1{t.Fatal(n)}
	}
	if n:=requestscope.Wrapped.Load(); n!=14 {t.Fatalf("wrapped %d launches, want 14",n)}
}
`)
	t.Chdir(filepath.Join(dir, "app"))
	sources := make(overlay.Sources)
	routes, err := discover(nil, true, sources)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"GBLScoped_", "GBLWithHeaders", "@gbl.headers", "Incoming:"} {
		if bytes.Contains(routes, []byte(forbidden)) {
			t.Fatalf("obsolete binding %s in %s", forbidden, routes)
		}
	}
	if !bytes.Contains(routes, []byte("EnableClientHeaders()")) || !bytes.Contains(routes, []byte("Handler: getOrder,")) {
		t.Fatalf("expected unmodified handler and header opt-in: %s", routes)
	}
	edited := string(sources[filepath.Join(dir, "app", "launch.go")])
	if len(sources) != 1 || !strings.Contains(edited, "go close(make(chan int))") {
		t.Fatalf("unexpected overlay: %s", edited)
	}
	body, _, ok := strings.Cut(edited, overlay.LaunchMarker)
	if !ok || strings.Count(body, "\n") != strings.Count(launch, "\n") {
		t.Fatal("original source lines moved")
	}
	manifest, err := overlay.Write(t.TempDir(), routes, true, sources)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", "-count=1", "-timeout=10s", "-overlay="+manifest, ".")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s\n%s", err, output, edited)
	}
	if data, err := os.ReadFile("launch.go"); err != nil || string(data) != launch {
		t.Fatal("on-disk source changed")
	}
	write("app/main.go", strings.Replace(source, "// @BeforeRequest", "", 1))
	sources = make(overlay.Sources)
	routes, err = discover(nil, true, sources)
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 0 || bytes.Contains(routes, []byte("EnableClientHeaders")) {
		t.Fatal("unexpected work without hooks")
	}
	write("contrib/observability/otel/otel.go", "package otel\n")
	write("app/tracing.go", "package main\nimport _ \"github.com/gblgo/contrib/observability/otel\"\n")
	routes, err = discover(nil, true, sources)
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) == 0 || bytes.Contains(routes, []byte("EnableClientHeaders")) || !bytes.Contains(routes, []byte(`Route: "/users/{id}"`)) {
		t.Fatalf("trace-only launch or route missing: %s", routes)
	}
	// Both rewrites must survive when a service function starts tasks.
	write("contrib/orm/gorm/gorm.go", "package gorm\nfunc Transaction(fn func()error)error{return fn()}\n")
	write("app/main.go", source)
	write("app/launch.go", strings.Replace(launch, "func launch(", "// @Transactional\nfunc launch(", 1))
	sources = make(overlay.Sources)
	routes, err = discover(nil, true, sources)
	if err != nil {
		t.Fatal(err)
	}
	edited = string(sources[filepath.Join(dir, "app", "launch.go")])
	if strings.Count(edited, overlay.LaunchMarker) != 1 || !strings.Contains(edited, ".Transaction(") {
		t.Fatal(edited)
	}
	manifest, err = overlay.Write(t.TempDir(), routes, true, sources)
	if err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command("go", "test", "-count=1", "-timeout=10s", "-overlay="+manifest, ".")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s\n%s", err, output, edited)
	}
}

func TestClientCoverage(t *testing.T) {
	for _, args := range [][]string{{"-coverprofile=app.out"}, {"-coverprofile", "app.out"}, {"-test.coverprofile=app.out"}, {"-cover"}} {
		flags, err := parseGoArgs("test", args, "")
		if err != nil {
			t.Fatal(err)
		}
		cover, err := flags.coverage("test", []byte("package main"), true)
		if err != nil || cover == nil {
			t.Fatalf("missing overlay coverage wrapper for %v: %v", args, err)
		}
	}
}
