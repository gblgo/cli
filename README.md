# GBL CLI

`gbl` scans active Go source files, generates routes and optional HTTP clients for
[GBL](https://github.com/gblgo/gbl) and passes it to Go as a build overlay.
Generated files stay outside the application checkout. The application depends
on the framework. The CLI is a separate development tool.

## Install

Use Go 1.27 or later.

```sh
go install github.com/gblgo/cli/cmd/gbl@latest
gbl -v
```

`gbl -v` prints the installed CLI version and platform, for example
`gbl version v1.0.2 windows/amd64`. It works offline outside a Go project.

Run `go env GOBIN GOPATH` to find the executable directory. Use `GOBIN` when set,
otherwise use the first `GOPATH` entry followed by `bin`.

- Windows — add that directory (typically `%USERPROFILE%\go\bin`) to your user
  Path under Environment Variables and open a new terminal.
- Linux and macOS — for the default directory, add `export PATH="$PATH:$HOME/go/bin"`
  to your shell profile (e.g. `~/.bashrc` or `~/.zshrc`) and start a new shell.
  Substitute the actual directory for a custom Go installation.

Manual `go install` and the CLI itself leave PATH unchanged. To run without installing, use
`go run github.com/gblgo/cli/cmd/gbl@latest run` from the main package directory.

If you used an older launcher, check `where.exe gbl` on Windows or `type -a gbl`
on Unix. Ensure the new installation comes first. Run `go version -m` with
the executable path to check for `github.com/gblgo/cli/cmd/gbl`.

## Run an application

In a new directory, run `go mod init example.com/hello` and
`go get github.com/gblgo/gbl`. Save this file as `main.go`.

```go
package main

import "github.com/gblgo/gbl"

func main() { gbl.Run() }

// @Get("/hello/{name}")
func hello(name string) string { return "Hello, " + name }
```

Run `gbl run` and open [the example route](http://localhost:9801/hello/Ada).
Run commands from the application's main package. Use package targets for tests
and builds. A named Go file omits generated routes.

| Task | Command |
| --- | --- |
| Run with build tags and application arguments | `gbl run -tags=demo . -port 8080` (the app must define `-port`) |
| Test | `gbl test ./...` |
| Measure coverage | `gbl test -coverprofile=coverage.out ./...` |
| Build | `gbl build -trimpath -o app .` |
| Build with coverage | `gbl build -cover -o app .` |

## Discovery and validation

By default, discovery includes the main package and eligible subpackages in the
same module. Use `// @Scan("api", "*Handler.go")` above `func main()` to narrow
subpackage selection. A single `// @Group("/users")` above a package declaration
prefixes all selected routes in that package. Each prefix and route must start
with `/` and contain a nonempty segment, even when combined. For example,
`@Get("/{id}")` becomes `/users/{id}`. Export handlers outside the main package.

The CLI checks annotation syntax and placement, handler visibility, the leading
slash and nonempty path of each directive. It rejects multiple results and
variadic handlers. At startup, `gbl.Run()` validates the complete paths, route
conflicts, handler types and binding plans before listening. A successful build
or a test that never starts the application can still miss a route conflict.

## Declarative HTTP clients

Import `_ "github.com/gblgo/cloud/client"` once in the application. Declare a
typed variable next to the interface. The CLI fills it in the build overlay.

```go
// @Client("user-service")
type UserClient interface {
    // @Get("/users/{id}")
    GetUser(id int64) (*User, error)

    // @Post("/users")
    CreateUser(ctx context.Context, user User) (*User, error)
}

var users UserClient
```

The CLI detects an optional first `context.Context` parameter on each method.
`users.GetUser(id)` uses the configured client timeout. Calling
`users.CreateUser(c.Context(), user)` also propagates the handler's cancellation
and deadline. Methods return `error` or `(T, error)`.
Client methods stay separate from incoming routes and their
`@Group` prefixes. Export the variable, methods and data types in selected
subpackages. Use package targets with `gbl run`, `gbl build` and `gbl test`
to include the generated implementation.

Enable `gbl.cloud.client.enabled` and configure the service instances in
`application.yaml`. See the [client example and binding rules](https://github.com/gblgo/cloud/tree/main/client).
This feature needs matching CLI and Cloud builds. Applications without
`@Client` declarations keep their existing dependencies.

Add a package function in a scanned file to prepare outgoing requests.
Import `"net/http"` and `"github.com/gblgo/cloud/client"`.

```go
// @BeforeRequest
func beforeRequest(in http.Header, req *client.Request) error {
    if gray := in.Get("X-Gray"); gray == "beta" || gray == "stable" {
        req.Header.Set("X-Gray", gray)
    }
    return nil
}
```

The CLI binds the hook automatically. Use `@BeforeRequest("user-service")` to
limit it to one service. Global hooks run first. An error stops the send.
With matching GBL core, CLI and client versions, calls from the same handler
share one read-only snapshot of the inbound headers. Change only `req.Header`,
which belongs to this outgoing request. Hooks get a nil `in` for independent
background calls. The overlay follows direct calls to local functions and
concrete methods. Runtime-selected interfaces and stored callbacks may
lose the association with the handler.

## IDE integration

In trusted GBL projects, the VS Code and GoLand plugins reuse an existing CLI
or install it if missing. On first verification they automatically add the
Go bin directory to your user PATH if needed. After a PATH update, restart
your terminal or IDE and check `gbl -v`.

Without a GBL plugin, choose one editor from the main package.

- `gbl init --vscode` prepares project settings and private adapters in
  `~/.gbl/vscode/bin`. Install the Go extension and Delve for debugging. Open
  the generated `.vscode/GBL.code-workspace` if existing settings conflict.
  The launcher names are `gbl Run <project>`, `gbl Debug <project>` and `gbl Test <project>`.
  Rerun setup to refresh the adapters after a CLI upgrade.
- `gbl init --goland` writes run and test configurations in `.run/`.
  A project named `goDemo` gets `gbl Run goDemo` and `gbl Test goDemo`.
  Their Go before-launch tasks use `go run github.com/gblgo/cli/cmd/gbl@latest`
  with `prepare` or `prepare-test`. They need access to the module proxy for resolution.

Plain `gbl init` prints usage. Custom editor configurations are preserved.
Normal run, test and build commands require no editor setup. IDE overlays
live under `~/.gbl/overlays`. A built application needs no CLI or source files.

## Development

Run `go test ./...` and `go vet ./...` here. Tests use temporary modules and
loopback connections for the debug adapter. To install a local build, use
`go install ./cmd/gbl`.
