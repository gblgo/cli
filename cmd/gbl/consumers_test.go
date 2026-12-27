// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"strings"
	"testing"
)

func TestConsumerOverlay(t *testing.T) {
	var d discovery
	src := `package main
import c "context"
// @Consumer("Orders")
func update(v Order) error{return nil}
// @Consumer("Canceled")
func cancel(c.Context,Order)error{return nil}
`
	if err := d.parseSource("orders.go", "", []byte(src)); err != nil {
		t.Fatal(err)
	}
	code, err := renderRoutes(d.routes.calls, d.reserved, d.consumers)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{rocketRuntime, `Subscribe("Orders", update)`, `SubscribeContext("Canceled", cancel)`} {
		if !strings.Contains(string(code), want) {
			t.Fatalf("missing %q: %s", want, code)
		}
	}
	for _, s := range []string{
		"// @Consumer(\"Orders\")\nfunc dup(v int)error{return nil}",
		"// @Consumer(\"bad/topic\")\nfunc fail(v int)error{return nil}",
		"// @Consumer(\"Other\")\nfunc fail(v int){}",
		"// @Consumer(\"Other\")\nfunc fail(v ...int)error{return nil}",
		"// @Consumer(\"Other\")\nfunc fail(v,w int)error{return nil}",
		"// @Consumer(\"Other\")\n// @Get(\"/x\")\nfunc fail(v int)error{return nil}",
	} {
		copy := d
		if err := copy.parseSource("bad.go", "", []byte("package main\n"+s)); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
}
