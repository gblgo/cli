// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"strings"
	"testing"
)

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
