// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"regexp"
)

const rocketRuntime = "github.com/gblgo/cloud-alibaba/rocketmq"

var topicPattern = regexp.MustCompile(`^[A-Za-z0-9_%+-]{1,127}$`)

type consumerDecl struct {
	topic, pkg, name string
	context          bool
	pos              token.Position
}

// The Go compiler infers the payload type at the generated registration.
// There is no reflection on the dispatch path or edit to the user's function.
func (d *discovery) registerConsumer(file *ast.File, fn *ast.FuncDecl, pkg string, a directive) error {
	topic, err := a.serviceName()
	if err != nil || !topicPattern.MatchString(topic) {
		return fmt.Errorf("%s: expected @Consumer(\"topic\") with a valid RocketMQ topic", a.pos)
	}
	for _, c := range d.consumers {
		if c.topic == topic {
			return fmt.Errorf("%s: duplicate @Consumer for %q, first declared at %s", a.pos, topic, c.pos)
		}
	}
	imports, err := importsOf(file)
	if err != nil {
		return err
	}
	params := fn.Type.Params.List
	ctx := len(params) > 0 && imports.matches(params[0].Type, "context", "Context")
	if ctx {
		params = params[1:]
	}
	bad := func() error {
		return fmt.Errorf("%s: @Consumer requires func(T) error or func(context.Context,T) error", a.pos)
	}
	if len(params) != 1 || fn.Type.Params.NumFields() != len(fn.Type.Params.List) || fn.Type.Results.NumFields() != 1 || !isIdent(fn.Type.Results.List[0].Type, "error") {
		return bad()
	}
	if _, variadic := params[0].Type.(*ast.Ellipsis); variadic {
		return bad()
	}
	d.consumers = append(d.consumers, consumerDecl{topic: topic, pkg: pkg, name: fn.Name.Name, context: ctx, pos: a.pos})
	return nil
}
