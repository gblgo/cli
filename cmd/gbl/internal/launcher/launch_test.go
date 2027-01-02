// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package launcher

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"
)

func TestDAPLaunchOptions(t *testing.T) {
	options, err := parseDAPArgs([]string{"dap", "--listen", "127.0.0.1:0", "--client-addr=localhost:3000", "--only-same-user=false", "--log"})
	if err != nil || options.listen != dapLoopback || options.onlySameUser || options.clientAddr != "localhost:3000" || !slices.Equal(options.forward, []string{"dap", "--only-same-user=false", "--log"}) {
		t.Fatal(options, err)
	}
	for _, args := range [][]string{nil, {"dap", "--listen"}, {"dap", "--only-same-user=nope"}} {
		if _, err := parseDAPArgs(args); err == nil {
			t.Error("accepted", args)
		}
	}
	for _, s := range []string{`["-tags","debug dev"]`, `"-tags 'debug dev'"`} {
		got, err := debugBuildFlags(json.RawMessage(s))
		if err != nil || !reflect.DeepEqual(got, []string{"-tags", "debug dev"}) {
			t.Fatal(got, err)
		}
	}
	if _, err := debugBuildFlags(json.RawMessage(`"'-bad"`)); err == nil {
		t.Error("accepted unclosed quote")
	}
}

func TestDAPLaunchPreservesArguments(t *testing.T) {
	body := []byte(`{"seq":3,"command":"launch","type":"request","arguments":{"mode":"exec","program":"app","unknown":17}}`)
	unchanged, err := prepareDebugLaunch(t.Context(), body)
	if err != nil || string(unchanged) != string(body) {
		t.Fatal("rewrote exec mode", err)
	}
	t.Setenv("GBL_LAUNCH_REMOVED", "old")
	value := "new"
	d := debugLaunch{Program: ".", Env: map[string]*string{"GBL_LAUNCH_REMOVED": nil, "GBL_LAUNCH_NEW": &value}}
	env := d.environment()
	if slices.Contains(env, "GBL_LAUNCH_REMOVED=old") || !slices.Contains(env, "GBL_LAUNCH_NEW=new") {
		t.Fatal("environment not merged")
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if dir, program, err := d.directories(); err != nil || dir != cwd || program != cwd {
		t.Fatal(dir, program, err)
	}
	modified, err := d.withGoFlags(body, "-overlay=test")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Seq       int
		Arguments struct {
			Unknown int
			Env     map[string]*string
		}
	}
	if err := json.Unmarshal(modified, &got); err != nil || got.Seq != 3 || got.Arguments.Unknown != 17 || got.Arguments.Env["GOFLAGS"] == nil || *got.Arguments.Env["GOFLAGS"] != "-overlay=test" {
		t.Fatalf("modified arguments %s %v", modified, err)
	}
}
