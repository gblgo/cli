// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTransactionAliases(t *testing.T) {
	for _, directive := range []string{"Transactional", "GlobalTransactional"} {
		dir := t.TempDir()
		src := "package main\n// @" + directive + "\nfunc save() (id int, err Failure) {return 0,nil}\n"
		for name, body := range map[string]string{"alias.go": "package main\ntype Failure = error", "save.go": src} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
		d := discovery{}
		if err := d.scanMain(sourcePackage{Dir: dir, ImportPath: "example.org/app", Name: "main", GoFiles: []string{"alias.go", "save.go"}}, false); err != nil {
			t.Fatal(err)
		}
		if got := string(d.databaseSources[filepath.Join(dir, "save.go")]); !strings.Contains(got, "return gblFailure") {
			t.Fatalf("error not propagated: %s", got)
		}
	}
}

func TestBodyKeyOptIn(t *testing.T) {
	for _, wrap := range []bool{true, false} {
		extra := ""
		if wrap {
			extra = "// @BodyKey(\"user\")\n"
		}
		src := "package main\n// @Client(\"users\")\ntype Users interface{\n// @Post(\"/users/{id}\")\n" + extra + "Save(id int, user User) error\n}\nvar users Users"
		var d discovery
		if err := d.parseSource("main.go", "", []byte(src)); err != nil {
			t.Fatal(err)
		}
		out, err := renderRoutes(nil, nil, nil, d.clients...)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out), `"user": a1`) != wrap {
			t.Fatal(string(out))
		}
	}
}

func TestTransactionWrapperLocals(t *testing.T) {
	var d discovery
	src := `package main
// @Transactional
func save(error, gblArg0 int, ids ...int) error { return nil }`
	if err := d.parseSource("save.go", "", []byte(src)); err != nil {
		t.Fatal(err)
	}
	out := string(d.databaseSources["save.go"])
	if !strings.Contains(out, "gblTx_save(gblArg1, gblArg2, gblArg3...)") ||
		!strings.Contains(out, "func gblTx_save(error, gblArg0 int, ids ...int)") {
		t.Fatal(out)
	}
}

func TestClientTimeArguments(t *testing.T) {
	var d discovery
	src := `package main
import clock "time"
// @Client("records")
type Records interface {
// @Get("/at/{when}")
Fetch(when clock.Time, until clock.Time) error
}
var records Records`
	if err := d.parseSource("main.go", "", []byte(src)); err != nil {
		t.Fatal(err)
	}
	out, err := renderRoutes(nil, nil, nil, d.clients...)
	if err != nil || strings.Count(string(out), "RFC3339Nano") != 2 {
		t.Fatalf("generated timestamps: %v\n%s", err, out)
	}
}
