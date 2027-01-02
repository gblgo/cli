// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"reflect"
	"testing"
)

func TestGoBuildFlagBoundaries(t *testing.T) {
	run, err := parseGoArgs("run", []string{"-tags", "local", "--", "-v", "-overlay", "arg"}, "")
	if err != nil || !reflect.DeepEqual(run.list, []string{"-tags", "local"}) || !reflect.DeepEqual(run.args, []string{"-tags", "local", ".", "-v", "-overlay", "arg"}) {
		t.Fatal(run, err)
	}
	args := []string{"-race", "-coverprofile=out", "-toolexec", "'tool with spaces' -v", "./...", "-args", "-overlay=custom"}
	g, err := parseGoArgs("test", args, "-trimpath")
	if err != nil || !reflect.DeepEqual(g.list, []string{"-race"}) {
		t.Fatal(g, err)
	}
	cov, err := g.coverage("test", []byte("routes"), true)
	if err != nil || cov == nil || cov.After != 4 || !reflect.DeepEqual(cov.Wrapper, []string{"tool with spaces", "-v"}) {
		t.Fatal(cov, err)
	}
	if plain, err := g.coverage("test", []byte("routes"), false); err != nil || plain != nil {
		t.Fatal(plain, err)
	}
	for _, bad := range [][]string{{"-overlay", "custom"}, {"-C", "other"}, {"-tags"}} {
		if _, err := parseGoArgs("build", bad, ""); err == nil {
			t.Error("accepted", bad)
		}
	}
	for _, bad := range []string{"-overlay=other", "'unfinished"} {
		if _, err := parseGoArgs("build", nil, bad); err == nil {
			t.Error("accepted defaults", bad)
		}
	}
}
