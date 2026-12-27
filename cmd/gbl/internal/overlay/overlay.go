// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

// Package overlay provides isolated Go builds and the persistent IDE manifest.
package overlay

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/gblgo/cli/cmd/gbl/internal/cli"
)

// ManifestName is also referenced by GoLand's before-launch configuration.
const ManifestName = "overlay.json"

// LaunchMarker separates line-preserving application code from CLI adapters.
const LaunchMarker = "\n// gbl:launch-helpers\n"

// Sources contains line-preserving replacements for the active application.
// Keys are absolute source paths. Only the Go tool sees these replacements.
type Sources map[string][]byte

// Run keeps generated inputs private to one invocation. In particular, two
// tests running with different build tags cannot overwrite each other's routes.
// The Go tool owns the output streams, including the test explorer's JSON.
func Run(goTool, action string, args []string, src []byte, cover *Coverage, sources Sources) error {
	params := []string{action}
	if len(src) > 0 {
		dir, err := os.MkdirTemp("", "gbl-routes-*")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(dir) }()
		manifest, err := write(dir, src, action == cli.Test, false, sources)
		if err != nil {
			return err
		}
		params = append(params, "-"+cli.OverlayFlag+"="+manifest)
		if cover != nil {
			flag, err := cover.flag(manifest)
			if err != nil {
				return err
			}
			// The last -toolexec takes precedence. Insert the composed
			// wrapper after the original option and before package targets.
			params = append(params, args[:cover.After]...)
			params = append(params, flag)
			args = args[cover.After:]
		}
	}
	cmd := exec.Command(goTool, append(params, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// Write publishes persistent IDE inputs with debugger locations for the
// generated code. Ordinary builds must not embed temporary directory names.
func Write(dir string, src []byte, test bool, sources ...Sources) (string, error) {
	return write(dir, src, test, true, sources...)
}

func write(dir string, src []byte, test, debug bool, sources ...Sources) (string, error) {
	if len(src) == 0 {
		// An IDE build still passes -overlay after the last route is removed.
		return publishOverlay(dir, map[string]string{})
	}
	// Test builds keep registration in an internal test file, outside
	// production coverage. Build and run use the coverage tool shim.
	names := []string{"zz_gbl_routes.go"}
	if test {
		names = append(names, "zz_gbl_routes_test.go")
	}
	root, err := os.Getwd()
	if err != nil {
		return "", err
	}
	var path string
	for _, name := range names {
		path = filepath.Join(root, name)
		if _, err := os.Lstat(path); err == nil {
			return "", fmt.Errorf("cannot add generated routes: %s already exists", path)
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	file := filepath.Join(dir, fmt.Sprintf("routes-%x.go", sha256.Sum256(src)))
	if debug {
		src, err = debugLocation(dir, src, 0)
		if err != nil {
			return "", err
		}
	}
	if err = ReplaceFile(file, src); err != nil {
		return "", err
	}
	files := map[string]string{path: file}
	for _, group := range sources {
		for original, data := range group {
			copyPath := filepath.Join(dir, fmt.Sprintf("scope-%x.go", sha256.Sum256(data)))
			if at := bytes.LastIndex(data, []byte(LaunchMarker)); debug && at >= 0 {
				data, err = debugLocation(dir, data, at+len(LaunchMarker))
				if err != nil {
					return "", err
				}
			}
			if err := ReplaceFile(copyPath, data); err != nil {
				return "", err
			}
			files[original] = copyPath
		}
	}
	return publishOverlay(dir, files)
}

// cmd/go remaps every overlay input to its original path. Give generated
// frames a separate, readable file outside that replacement map.
func debugLocation(dir string, data []byte, at int) ([]byte, error) {
	path := filepath.Join(dir, fmt.Sprintf("generated-%x.go", sha256.Sum256(data[at:])))
	if err := ReplaceFile(path, data[at:]); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.Write(data[:at])
	fmt.Fprintf(&buf, "//line %s:1:1\n", filepath.ToSlash(path))
	buf.Write(data[at:])
	return buf.Bytes(), nil
}

// publishOverlay writes the replacement mapping as a complete manifest and returns its path.
func publishOverlay(dir string, files map[string]string) (string, error) {
	overlay := filepath.Join(dir, ManifestName)
	data, err := json.Marshal(map[string]map[string]string{"Replace": files})
	if err != nil {
		return "", err
	}
	return overlay, ReplaceFile(overlay, data)
}

// ReplaceFile publishes a complete file so overlapping Run and Test builds
// cannot observe a truncated source file or a partially written manifest.
func ReplaceFile(path string, data []byte) error {
	if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, data) {
		return nil
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".gbl-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(data)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	// Windows can briefly deny replacement while the Go tool has the file
	// open. A concurrent prepare may already have published the same bytes.
	for attempt := 0; ; attempt++ {
		err := os.Rename(f.Name(), path)
		if err == nil || runtime.GOOS != "windows" || attempt == 6 {
			return err
		}
		if current, readErr := os.ReadFile(path); readErr == nil && bytes.Equal(current, data) {
			return nil
		}
		time.Sleep((1 << attempt) * time.Millisecond)
	}
}
