// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

// Command gbl prepares annotated routes and runs the Go tool from the main package.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/gblgo/cli/cmd/gbl/internal/cli"
	"github.com/gblgo/cli/cmd/gbl/internal/launcher"
	"github.com/gblgo/cli/cmd/gbl/internal/overlay"
)

const framework = cli.Framework

// usage describes CLI commands, route annotations and optional editor setup.
const usage = `Usage: ` + initUsage + `
       gbl run [build flags] [. program arguments]
       gbl build [go build flags] [.]
       gbl test [go test flags] [./...]
       gbl -v    Print the CLI version and platform.

Run from the main package. By default GBL scans it and all eligible subpackages
in the same module. To limit additional files, put this directly above func main:
  // @Scan("api", "internal/**/*Controller.go", "*Handler.go")
Directories include descendants. Bare filenames match at any depth. The main
package is always scanned. Paths, filenames and annotations are case-sensitive.
Use // @Get("/users/{id}") above a function. Export it outside the main package.
Supported verbs: @Get, @Post, @Put, @Patch, @Delete, @Head, @Options.
Optional HTTP documentation: @Operation, @Description, @Tag, @Param, @Response, @Hidden.
Use @Async on custom task submitters and @Worker on dedicated worker loops.
Routes use annotations only. Generated Go files stay outside the project.
Use // @Group("/api") above one package declaration for that package's route prefix.
Use // @Client("users") above a client interface with annotated HTTP methods.
Declare one variable of that interface type in the same file for the CLI to fill.
Client methods may take context.Context first to propagate cancellation and deadlines.
Use // @BeforeRequest above func(http.Header, *client.Request) error to prepare outgoing requests.
Read the shared inbound snapshot and write to req.Header. Use @BeforeRequest("users") for one service.
Native go statements in the application inherit the snapshot, including after the response.
Submit(task) methods and function queues bind the submitting request to each task.
Mark custom submitters with // @Async and custom long-lived consumers with // @Worker.
Declare a package variable of type orm.BaseMapper[Model, Key] for GORM operations.
Use // @Mapper on an interface with @Select, @Insert, @Update or @Delete SQL methods.
Use // @Transactional on a local service function, or // @GlobalTransactional for Seata.
Register global middleware and exception handlers in code before gbl.Run().
Use package targets for build and test. Named .go files omit generated routes.
Use "gbl run . -port 8080" to pass flags to the application.

Optional setup without a GBL editor plugin:
  gbl init --goland  Create GoLand run and test configurations in .run.
  gbl init --vscode  Configure VS Code debugging and tests with local adapters.
Running, testing and building need no init. Debugging requires Delve.
Route conflicts and parameter binding are checked at application startup.
`

// main prints help or executes a CLI action while preserving command failure exit codes.
func main() {
	if err := run(os.Args[0], os.Args[1:]); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() > 0 {
			os.Exit(exit.ExitCode())
		}
		fmt.Fprintln(os.Stderr, "gbl:", err)
		os.Exit(1)
	}
}

// VS Code uses private copies of this executable as its Go and Delve tools.
func run(name string, args []string) error {
	switch strings.TrimSuffix(filepath.Base(name), ".exe") {
	case cli.DelveAdapter:
		return launcher.RunDelve(args)
	case cli.GoAdapter:
		return launcher.RunGo(args, execute)
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(usage)
		return nil
	}
	if args[0] == "-v" {
		if len(args) != 1 {
			return errors.New("usage: gbl -v")
		}
		version := "(devel)"
		if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
			version = info.Main.Version
		}
		fmt.Printf("gbl version %s %s/%s\n", version, runtime.GOOS, runtime.GOARCH)
		return nil
	}
	return execute(args[0], args[1:])
}

// execute waits for the Go command before releasing its temporary inputs.
//
// GoLand calls prepare and prepare-test to refresh separate application
// and test manifests on disk. The VS Code extension reads stdout directly.
// debug-flags prints GOFLAGS for Delve, and test-source writes Go source
// for the test overlay. Library packages leave stdout empty.
// Keep diagnostics on stderr so they stay out of the generated flags and source.
func execute(action string, args []string) error {
	var debugDir string
	if action == cli.DebugFlags {
		for i, arg := range args {
			if arg == "--" {
				if len(args[i+1:]) != 1 {
					return errors.New("debug-flags expects one directory after --")
				}
				debugDir, args = args[i+1], args[:i]
				break
			}
		}
	}
	switch action {
	case cli.CoverTool:
		// Go invokes this helper via -toolexec during coverage builds.
		// Forward the tool's streams without running route discovery again.
		return overlay.CoverTool(args)
	case cli.Init:
		return initializeProject(args)
	case cli.Prepare, cli.PrepareTest:
		if len(args) != 0 {
			return fmt.Errorf("%s takes no arguments", action)
		}
	case cli.Run, cli.Test, cli.Build, cli.TestSource, cli.DebugFlags:
	default:
		return fmt.Errorf("unknown command %q (use gbl help)", action)
	}
	defaults, err := exec.Command(cli.GoTool, "env", cli.GoFlagsEnv).Output()
	if err != nil {
		return fmt.Errorf("reading GOFLAGS: %w", err)
	}
	flags, err := parseGoArgs(action, args, string(defaults))
	if err != nil {
		return err
	}
	if debugDir != "" {
		defaults, err = prepareDebugDirectory(debugDir, flags.list, defaults)
		if err != nil {
			return err
		}
	}
	test := action == cli.Test || action == cli.TestSource || action == cli.PrepareTest
	// Debug builds reserve test identifiers without registering test-only handlers.
	sources := make(overlay.Sources)
	data, err := discover(flags.list, test || action == cli.DebugFlags, sources)
	if err != nil {
		return err
	}
	switch action {
	case cli.Prepare, cli.PrepareTest:
		return prepareIDE(data, test, sources)
	case cli.DebugFlags:
		return printDebugFlags(data, strings.TrimSpace(string(defaults)), sources)
	case cli.TestSource:
		// GoLand publishes its own overlay. Carry scoped inputs in a Go
		// comment so single-file projects keep the original protocol.
		if len(sources) != 0 {
			bundle, err := json.Marshal(sources)
			if err != nil {
				return err
			}
			if _, err = fmt.Fprintf(os.Stdout, "// gbl:scopes %s\n", bundle); err != nil {
				return err
			}
		}
		_, err := os.Stdout.Write(data)
		return err
	}
	cover, err := flags.coverage(action, data, len(sources) > 0)
	if err != nil {
		return err
	}
	return overlay.Run(cli.GoTool, action, flags.args, data, cover, sources)
}
