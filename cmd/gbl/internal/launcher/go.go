// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

// Package launcher runs Go tooling and Delve with the application build overlay.
package launcher

import (
	"os"
	"os/exec"

	"github.com/gblgo/cli/cmd/gbl/internal/cli"
)

// RunGo is the workspace's go.alternateTools.go entry. Only go test
// invocations launched from the workspace root can receive a route overlay.
func RunGo(args []string, execute func(string, []string) error) error {
	goTool, err := exec.LookPath(cli.GoTool)
	if err != nil {
		return err
	}
	if len(args) == 0 || args[0] != cli.Test || !inTestRoot(os.Getenv(cli.TestRootEnv)) {
		return startTool(goTool, args)
	}

	return execute(cli.Test, args[1:])
}

// inTestRoot checks whether GBL_TEST_ROOT and the working directory refer
// to the same directory, regardless of path spelling. If the variable is
// unset, either lookup fails, or the directories differ, RunGo forwards
// the original command without generating routes.
func inTestRoot(root string) bool {
	if root == "" {
		return false
	}
	info, err := os.Stat(root)
	if err != nil {
		return false
	}
	cwd, err := os.Stat(".")
	return err == nil && os.SameFile(info, cwd)
}
