// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package launcher

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestDAPHeaderLimit(t *testing.T) {
	for _, n := range []int{32, 8192, maxDAPHeaderBytes} {
		frame := "X-Optional: " + strings.Repeat("a", n) + "\r\nContent-Length: 3\r\n\r\nabc"
		body, err := readDAPMessage(bufio.NewReaderSize(strings.NewReader(frame), 32))
		if n < maxDAPHeaderBytes && (err != nil || string(body) != "abc") {
			t.Errorf("header length %d: %v", n, err)
		}
		if n >= maxDAPHeaderBytes && err == nil {
			t.Fatal("accepted oversized header")
		}
	}
}

type shortOutput struct{ calls, fail int }

func (w *shortOutput) Write(p []byte) (int, error) {
	w.calls++
	if w.calls == w.fail {
		return len(p) - 1, nil
	}
	return len(p), nil
}
func TestShortDAPWrites(t *testing.T) {
	for _, fail := range []int{1, 2} {
		if err := writeDAPMessage(&shortOutput{fail: fail}, []byte("hello")); !errors.Is(err, io.ErrShortWrite) {
			t.Errorf("write %d silently truncated, err=%v", fail, err)
		}
	}
}

func TestDAPFrameRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	for _, s := range []string{"abc", "中文", ""} {
		if err := writeDAPMessage(&buf, []byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	rd := bufio.NewReader(&buf)
	for _, want := range []string{"abc", "中文", ""} {
		if got, err := readDAPMessage(rd); err != nil || string(got) != want {
			t.Fatalf("body=%s err=%v", got, err)
		}
	}
	for _, frame := range []string{"\r\n", "Content-Length: -1\r\n\r\n", "Content-Length: 3\r\n\r\nxy", "Content-Length: 1\r\ncontent-length: 2\r\n\r\nxy"} {
		if _, err := readDAPMessage(bufio.NewReader(strings.NewReader(frame))); err == nil {
			t.Errorf("accepted %q", frame)
		}
	}
}
