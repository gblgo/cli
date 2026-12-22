// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"bytes"
	"debug/buildinfo"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/gblgo/cli/cmd/gbl/internal/cli"
)

// VS Code's alternateTools needs two executable names. Copy the running CLI
// so setup also works from a temporary go run binary and across volumes.
func installAdapters(paths ...string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		return err
	}
	pending := make(map[string]os.FileInfo)
	for _, path := range paths {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			pending[path] = nil
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("refusing to replace non-regular adapter %s", path)
		}
		current, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.Equal(current, data) && (isWindows || info.Mode().Perm()&0100 != 0) {
			continue
		}
		// Older configurations used the framework's launcher at the same paths.
		build, err := buildinfo.Read(bytes.NewReader(current))
		if err != nil || (build.Path != cli.Package && build.Path != cli.Framework+"/cmd/gbl/internal/launcher") {
			return fmt.Errorf("refusing to replace unrelated file %s", path)
		}
		pending[path] = info
	}
	for path, previous := range pending {
		if err := publishAdapter(path, previous, data); err != nil {
			return err
		}
	}
	return nil
}

func publishAdapter(path string, previous os.FileInfo, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".gbl-adapter-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err := os.Chmod(f.Name(), 0755); err != nil {
		return err
	}
	if previous == nil {
		// Never replace a file that appeared while staging the adapter.
		if err := os.Link(f.Name(), path); err == nil {
			return nil
		}
		dst, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0755)
		if err != nil {
			return err
		}
		_, err = dst.Write(data)
		if err = errors.Join(err, dst.Close()); err != nil {
			return errors.Join(err, os.Remove(path))
		}
		return nil
	}
	current, err := os.Lstat(path)
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(previous, current) {
		return fmt.Errorf("adapter changed during setup: %s", path)
	}
	return os.Rename(f.Name(), path)
}
