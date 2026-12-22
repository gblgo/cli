// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
)

const (
	isWindows = runtime.GOOS == "windows"
	toolHome  = ".gbl"

	goLandFlag = "--goland"
	vsCodeFlag = "--vscode"
	initUsage  = "gbl init [" + goLandFlag + "|" + vsCodeFlag + "]"
)

func executableName(name string) string {
	if isWindows {
		return name + ".exe"
	}
	return name
}

// initializeProject configures exactly one editor and never installs a global command.
func initializeProject(args []string) error {
	if len(args) == 0 {
		fmt.Println("Usage:", initUsage)
		return nil
	}
	if len(args) != 1 || (args[0] != goLandFlag && args[0] != vsCodeFlag) {
		return errors.New("usage: " + initUsage)
	}
	if err := listPackages(nil, []string{"."}, checkMainPackage); err != nil {
		return err
	}
	if args[0] == goLandFlag {
		return initializeGoLand()
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	return initializeVSCode(home)
}
