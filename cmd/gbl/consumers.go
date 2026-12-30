// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/token"
	"os/exec"
	"regexp"

	"github.com/gblgo/cli/cmd/gbl/internal/cli"
)

const (
	rocketRuntime       = "github.com/gblgo/contrib/mq/rocketmq"
	legacyRocketRuntime = "github.com/gblgo/cloud-alibaba/rocketmq"
)

// Each adapter has its own subscription registry. Send every generated
// registration to the same package the application uses, regardless of alias.
type rocketImports struct {
	current, legacy bool
}

func (r *rocketImports) add(path string) {
	switch path {
	case rocketRuntime:
		r.current = true
	case legacyRocketRuntime:
		r.legacy = true
	}
}

func (r rocketImports) resolve(goMod string) (string, error) {
	// A consumer can rely entirely on generated imports. Ask Go to read
	// its module file without resolving dependencies or changing the file.
	if !r.current && !r.legacy && goMod != "" {
		data, err := exec.Command(cli.GoTool, "mod", "edit", "-json", goMod).Output()
		if err != nil {
			return "", fmt.Errorf("read RocketMQ dependencies in %s: %w", goMod, err)
		}
		var mod struct {
			Require []struct{ Path string }
		}
		if err := json.Unmarshal(data, &mod); err != nil {
			return "", fmt.Errorf("decode RocketMQ dependencies in %s: %w", goMod, err)
		}
		for _, dep := range mod.Require {
			r.add(dep.Path)
		}
	}
	if r.current && r.legacy {
		return "", fmt.Errorf("choose one RocketMQ adapter: %s or %s", rocketRuntime, legacyRocketRuntime)
	}
	if r.legacy {
		return legacyRocketRuntime, nil
	}
	return rocketRuntime, nil
}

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
