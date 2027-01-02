// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

//go:build integration

package launcher

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// This opt-in test uses the real Delve adapter and only debugs an executable
// built from the local fixture. A reverse connection avoids fixed ports.
func TestDelveSession(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "main.go")
	program := filepath.Join(root, "probe")
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	if err := os.WriteFile(file, []byte("package main\nfunc main(){println(42)}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	build := exec.CommandContext(t.Context(), "go", "build", "-gcflags=all=-N -l", "-o", program, file)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("compile: %s %v", out, err)
	}
	editor, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer editor.Close()
	deadline := time.Now().Add(30 * time.Second)
	if err := editor.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GBL_DEBUG_ROUTES", "1")
	done := make(chan error, 1)
	go func() { done <- RunDelve([]string{"dap", "--client-addr=" + editor.Addr().String()}) }()
	conn, err := editor.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	seq := 0
	send := func(cmd string, args map[string]any) {
		t.Helper()
		seq++
		msg, err := json.Marshal(map[string]any{"seq": seq, "type": "request", "command": cmd, "arguments": args})
		if err != nil {
			t.Fatal(err)
		}
		if err = writeDAPMessage(conn, msg); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(want string, success bool) {
		t.Helper()
		for {
			data, err := readDAPMessage(reader)
			if err != nil {
				t.Fatalf("waiting for %s: %v", want, err)
			}
			var resp struct {
				Type, Command, Event, Message string
				Success                       bool
				RequestSeq                    int `json:"request_seq"`
			}
			if err := json.Unmarshal(data, &resp); err != nil {
				t.Fatal(err)
			}
			if resp.Type == "event" {
				if resp.Event == want {
					return
				}
				continue
			}
			if resp.RequestSeq != seq || resp.Command != want || resp.Success != success {
				t.Fatalf("waiting for %s, got %s", want, data)
			}
			return
		}
	}
	send("initialize", map[string]any{"adapterID": "go", "linesStartAt1": true, "columnsStartAt1": true, "pathFormat": "path"})
	wait("initialize", true)
	send("launch", map[string]any{"mode": "debug", "program": file})
	wait("launch", false)
	send("launch", map[string]any{"mode": "exec", "program": program, "cwd": root, "stopOnEntry": true})
	wait("launch", true)
	send("configurationDone", map[string]any{})
	wait("configurationDone", true)
	send("threads", map[string]any{})
	wait("threads", true)
	send("disconnect", map[string]any{"terminateDebuggee": true})
	wait("disconnect", true)
	_ = conn.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Delve did not exit")
	}
}
