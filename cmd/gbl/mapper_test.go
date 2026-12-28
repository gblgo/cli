// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"bytes"
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/gblgo/cli/cmd/gbl/internal/overlay"
)

func TestDatabaseOverlay(t *testing.T) {
	const source = `package service
import orm "github.com/gblgo/contrib/orm/gorm"
type user struct{ Id int64 }
// @Mapper
type UserMapper interface {
	orm.BaseMapper[user,int64]
	// @Select("SELECT * FROM users WHERE id = @id OR parent_id = @id")
	Get(id int64) (*user,error)
	// @Delete("DELETE FROM users WHERE id = @id")
	Remove(id int64)
}
var users UserMapper

// @Transactional
func update(x,y int64, names ...string) (first,second int64,err error) {
	users.Remove(x)
	return x,y,nil
}
// @GlobalTransactional(timeout="30s")
func order() error { return nil }
`
	var d discovery
	if err := d.parseSource("service.go", "service", []byte(source)); err != nil {
		t.Fatal(err)
	}
	out := string(d.databaseSources["service.go"])
	if _, err := parser.ParseFile(token.NewFileSet(), "service.go", out, parser.AllErrors); err != nil {
		t.Fatal(err)
	}
	body, _, ok := strings.Cut(out, overlay.LaunchMarker)
	if !ok || strings.Count(body, "\n") != strings.Count(source, "\n") || len(d.routes.calls) != 0 {
		t.Fatal(out)
	}
	for _, fragment := range []string{
		"var users UserMapper = gblMapper_UserMapper", "orm.NewMapper[user,int64]()",
		"orm.Select[*user]", "orm.Must(orm.Exec", "orm.Transaction(",
		"gblTx_update(x, y, names...)", `GlobalTransactional("order", 30000000000,`,
	} {
		if !strings.Contains(out, fragment) {
			t.Fatalf("missing %q in %s", fragment, out)
		}
	}
	const base = `package service
import other "github.com/gblgo/contrib/orm/gorm"
var first,second other.BaseMapper[local,string]
var manual other.BaseMapper[local,string] = other.NewMapper[local,string]()
`
	if err := d.parseSource("model.go", "service", []byte(base)); err != nil {
		t.Fatal(err)
	}
	if bytes.Count(d.databaseSources["model.go"], []byte("other.NewMapper[")) != 3 {
		t.Fatalf("%s", d.databaseSources["model.go"])
	}
}

func TestDatabaseDiagnostics(t *testing.T) {
	for _, tc := range []struct{ source, reason string }{
		{"// @Transactional\n// @GlobalTransactional\nfunc run(){}", "cannot combine"},
		{"// @GlobalTransactional(timeout=\"1ms\")\nfunc run(){}", "invalid Seata timeout"},
		{"// @Transactional\nfunc run[T any](){}", "non-generic"},
		{"// @Transactional\nfunc main(){}", "ordinary"},
		{"// @Transactional\nfunc run()(error,int){panic(1)}", "error last"},
		{"// @Mapper\ntype M struct{}", "interface"},
		{"// @Select(\"SELECT 1\")\nfunc run(){}", "Mapper"},
		{"// @Mapper\ntype M interface{\n// @Update(\"UPDATE u SET x = @x\")\nF(y int) error\n}", "unknown SQL parameter @x"},
		{"// @Mapper\ntype M interface{\n// @Insert(\"INSERT INTO u VALUES (1)\")\nF(y int) error\n}", "unused SQL parameter"},
		{"// @Mapper\ntype M interface{\n// @Select(\"SELECT 1\")\nF() error\n}", "one result"},
		{"// @Mapper\ntype M interface{\n// @Delete(\"DELETE FROM u\")\nF() bool\n}", "affected rows"},
		{"// @Mapper\ntype M interface{\n// @Delete(\"DELETE FROM u\")\nF() error\n}", "uninitialized variable"},
		{"// @Client(\"orders\")\ntype M interface{\n// @Select(\"/orders\")\nF() error\n}", "HTTP annotation"},
	} {
		var d discovery
		err := d.parseSource("test.go", "", []byte("package main\n"+tc.source))
		if err == nil || !strings.Contains(err.Error(), tc.reason) || !strings.Contains(err.Error(), "test.go:") {
			t.Errorf("%s: got %v, want %q", tc.source, err, tc.reason)
		}
	}
}
