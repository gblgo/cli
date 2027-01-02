// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"strings"
	"testing"
)

func TestSQLLiteral(t *testing.T) {
	var d discovery
	err := d.parseSource("mapper.go", "", []byte("package main\n// @Mapper\ntype M interface{\n// @Select(\"SELECT 'ops@example.org'\")\nGet() (string,error)\n}\nvar m M\n"))
	if err != nil {
		t.Fatalf("string literal treated as parameter: %v", err)
	}
}

func TestMapperBinaryAndShadowedParameters(t *testing.T) {
	var d discovery
	src := `package main
import orm "github.com/gblgo/contrib/orm/gorm"
// @Mapper
type M interface {
// @Select("SELECT hex(@orm), 3 IN (@ids), 4 IN (@list)")
Read(orm,ids []byte, list []int) (string,error)
}
var m M`
	if err := d.parseSource("mapper.go", "", []byte(src)); err != nil {
		t.Fatal(err)
	}
	out := string(d.databaseSources["mapper.go"])
	if !strings.Contains(out, "hex( ?), 3 IN (?), 4 IN (?)") ||
		!strings.Contains(out, "orm.Select[string]") || strings.Count(out, "Read(orm") != 1 {
		t.Fatal(out)
	}
}

func TestSQLMarkers(t *testing.T) {
	got := sqlParameters("SELECT @@version, '@a', 'o''@b', $tag$@c$tag$, @name, @name, @用户 /*@d*/ -- @e\n")
	if len(got) != 3 || got[0].name != "name" || got[1].name != "name" || got[2].name != "用户" {
		t.Fatal(got)
	}
}

func TestSQLBindPositions(t *testing.T) {
	var d discovery
	src := `package main
// @Mapper
type M interface {
// @Select("SELECT '@id?' || (@id+@id) /* @id */")
Get(id int) (string,error)
// @Select("SELECT @id+@id")
Double(id int) (int,error)
}
var m M`
	if err := d.parseSource("mapper.go", "", []byte(src)); err != nil {
		t.Fatal(err)
	}
	out := string(d.databaseSources["mapper.go"])
	for _, want := range []string{"SELECT '@id?' || (?+?) /* @id */", "SELECT ?+?", "gorm.io/gorm/clause"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %s", want, out)
		}
	}
}
