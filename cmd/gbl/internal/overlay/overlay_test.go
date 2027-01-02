// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package overlay

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readOverlay(t *testing.T, path string) map[string]string {
	t.Helper()
	var manifest struct{ Replace map[string]string }
	if err := json.Unmarshal(readSource(t, path), &manifest); err != nil {
		t.Fatal(err)
	}
	return manifest.Replace
}
func readSource(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestDebugOverlayAndCollision(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	t.Chdir(root)
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(root, "main.go")
	source := "package main\nfunc main() {}\n"
	if err := os.WriteFile(original, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	sources := Sources{original: []byte(source + LaunchMarker + "func helper() {}\n")}
	manifest, err := Write(dir, []byte("package main\n"), true, sources)
	if err != nil {
		t.Fatal(err)
	}
	files := readOverlay(t, manifest)
	if len(files) != 2 || files[filepath.Join(root, "zz_gbl_routes_test.go")] == "" {
		t.Fatal(files)
	}
	if got := string(readSource(t, files[original])); !strings.HasPrefix(got, source+LaunchMarker+"//line ") || !strings.Contains(got, "func helper()") {
		t.Fatal(got)
	}
	if string(readSource(t, original)) != source {
		t.Fatal("debug build modified source")
	}
	if err := os.WriteFile(filepath.Join(root, "zz_gbl_routes.go"), []byte("package main"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(dir, []byte("package main"), false); err == nil {
		t.Fatal("accepted filename collision")
	}
	manifest, err = Write(dir, nil, false)
	if err != nil || len(readOverlay(t, manifest)) != 0 {
		t.Fatal("stale routes", err)
	}
}

func TestCoverInputsExcludeOnlyGeneratedCode(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	t.Chdir(root)
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(root, "source file.go")
	routes := filepath.Join(root, "zz_gbl_routes.go")
	base := "package main\nfunc main(){}\n"
	tail := LaunchMarker + "func helper(){}\n"
	manifest, err := write(dir, []byte("package main\n"), false, false, Sources{original: []byte(base + tail)})
	if err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "config")
	list := filepath.Join(dir, "outfiles")
	vars, sourceOut, routeOut := filepath.Join(dir, "vars"), filepath.Join(dir, "source"), filepath.Join(dir, "route")
	if err := os.WriteFile(list, []byte(strings.Join([]string{vars, sourceOut, routeOut}, "\r\n")+"\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, inline := range []bool{true, false} {
		flags := []string{"-pkgcfg", cfg}
		if inline {
			flags = append(flags, "-outfilelist="+list)
		} else {
			flags = append(flags, "-outfilelist", list)
		}
		helpers := map[string][]byte{}
		args, reduced, err := coverInputs(manifest, append(flags, original, routes), helpers)
		if err != nil {
			t.Fatal(err)
		}
		if len(args) != len(flags)+1 || string(readSource(t, args[len(args)-1])) != base || string(helpers[sourceOut]) != tail {
			t.Fatalf("args=%v helpers=%v", args, helpers)
		}
		if string(readSource(t, reduced)) != vars+"\n"+sourceOut+"\n" || string(readSource(t, routeOut)) != "package main\n" {
			t.Fatal("wrong cover outputs")
		}
	}
	if _, _, err := coverInputs(manifest, []string{"-pkgcfg", cfg, original}, nil); err == nil {
		t.Fatal("accepted missing output list")
	}
}
