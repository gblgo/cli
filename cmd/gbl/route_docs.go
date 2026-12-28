// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
)

var docDirectives = []string{"Operation", "Description", "Tag", "Param", "Response", "Hidden"}

// routeDoc belongs to the handler, including all verbs declared on it.
// Keep the CLI independent of both the framework and the Swagger adapter.
type routeDoc struct {
	pos                  token.Position
	summary, description string
	tags                 []string
	params, examples     map[string]string
	responses            map[int]string
	hidden               bool
}

// docArgs accepts literals only. Parsing a call preserves commas, escaped
// quotes and raw strings in descriptions and JSON examples.
func docArgs(a directive) ([]string, error) {
	if a.name == "Hidden" && a.args == "" {
		return nil, nil
	}
	expr, err := parser.ParseExpr("doc" + a.args)
	call, ok := expr.(*ast.CallExpr)
	if err != nil || !ok || call.Ellipsis.IsValid() {
		return nil, fmt.Errorf("%s: invalid @%s arguments", a.pos, a.name)
	}
	if fun, ok := call.Fun.(*ast.Ident); !ok || fun.Name != "doc" {
		return nil, fmt.Errorf("%s: invalid @%s arguments", a.pos, a.name)
	}
	var args []string
	for i, arg := range call.Args {
		lit, ok := arg.(*ast.BasicLit)
		if ok && a.name == "Response" && i == 0 && lit.Kind == token.INT {
			args = append(args, lit.Value)
			continue
		}
		if !ok || lit.Kind != token.STRING {
			return nil, fmt.Errorf("%s: @%s argument %d must be a quoted string", a.pos, a.name, i+1)
		}
		v, err := strconv.Unquote(lit.Value)
		if err != nil || (strings.TrimSpace(v) == "" && !(a.name == "Param" && i == 2)) {
			return nil, fmt.Errorf("%s: invalid @%s argument %d", a.pos, a.name, i+1)
		}
		args = append(args, v)
	}
	return args, nil
}

func (d *routeDoc) add(a directive) error {
	args, err := docArgs(a)
	if err != nil {
		return err
	}
	duplicate := func() error { return fmt.Errorf("%s: duplicate @%s %s", a.pos, a.name, a.args) }
	switch a.name {
	case "Hidden":
		if len(args) != 0 {
			return fmt.Errorf("%s: @Hidden takes no arguments", a.pos)
		}
		if d.hidden {
			return duplicate()
		}
		d.hidden = true
	case "Operation", "Description", "Tag":
		if len(args) != 1 {
			return fmt.Errorf("%s: expected @%s(\"text\")", a.pos, a.name)
		}
		switch a.name {
		case "Operation":
			if d.summary != "" {
				return duplicate()
			}
			d.summary = args[0]
		case "Description":
			if d.description != "" {
				return duplicate()
			}
			d.description = args[0]
		case "Tag":
			if slices.Contains(d.tags, args[0]) {
				return duplicate()
			}
			d.tags = append(d.tags, args[0])
		}
	case "Param":
		if len(args) != 2 && len(args) != 3 {
			return fmt.Errorf("%s: expected @Param(\"name\", \"description\") with an optional quoted example", a.pos)
		}
		if d.params == nil {
			d.params = make(map[string]string)
		}
		if _, ok := d.params[args[0]]; ok {
			return duplicate()
		}
		d.params[args[0]] = args[1]
		if len(args) == 3 {
			if d.examples == nil {
				d.examples = make(map[string]string)
			}
			d.examples[args[0]] = args[2]
		}
	case "Response":
		if len(args) != 2 {
			return fmt.Errorf("%s: expected @Response(200, \"description\")", a.pos)
		}
		status, err := strconv.Atoi(args[0])
		if err != nil || len(args[0]) != 3 || status < 100 || status > 599 {
			return fmt.Errorf("%s: invalid @Response status %q", a.pos, args[0])
		}
		if d.responses == nil {
			d.responses = make(map[int]string)
		}
		if _, ok := d.responses[status]; ok {
			return duplicate()
		}
		d.responses[status] = args[1]
	}
	return nil
}

// Emit quoted Go literals only for annotated routes. Plain applications
// retain the original route table and require no documentation dependency.
func (d *routeDoc) render(dst *bytes.Buffer, lib string) {
	fmt.Fprintf(dst, ",Doc:&%s.RouteDoc{Summary:%q,Description:%q,Tags:%#v,Params:%#v,Examples:%#v,Responses:%#v,Hidden:%t}",
		lib, d.summary, d.description, d.tags, d.params, d.examples, d.responses, d.hidden)
}
