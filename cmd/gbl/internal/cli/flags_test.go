// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package cli

import "testing"

func TestGoFlagConsumption(t *testing.T) {
	cases := []struct {
		arg                      string
		test, known, value, list bool
	}{
		{"--race", false, true, false, true}, {"-tags=dev", false, true, true, true}, {"-o", false, true, true, false}, {"--trimpath", false, true, false, false}, {"-test.run", true, true, true, false}, {"-test.run", false, false, false, false}, {"-test.short", true, true, false, false}, {"-vet", true, true, true, false}, {"-custom", true, false, false, false},
	}
	for _, tc := range cases {
		key, val, assigned := SplitFlag(tc.arg)
		if assigned != (tc.arg == "-tags=dev") || assigned && val != "dev" {
			t.Fatal(tc.arg, val)
		}
		if got := GoFlag(key, tc.test); got.Known != tc.known || got.TakesValue != tc.value || got.ForList != tc.list {
			t.Errorf("%s: %+v", tc.arg, got)
		}
	}
}
