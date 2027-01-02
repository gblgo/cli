# GBL CLI

`gbl` scans active Go source files, generates routes and optional HTTP clients for
[GBL](https://github.com/gblgo/gbl) and passes it to Go as a build overlay.
Generated files stay outside the application checkout. The application depends
on the framework. The CLI is a separate development tool.

## Install

Use Go 1.27 or later. CLI `v0.2.0` supports the original Cloud Alibaba adapter. For Contrib RocketMQ, [build the current CLI from source](https://github.com/gblgo/examples/tree/main/microservices#run-from-sibling-checkouts) until `v0.2.1` is published. The command below installs the latest published CLI.

```sh
go install github.com/gblgo/cli/cmd/gbl@latest
gbl -v
```

`gbl -v` prints the installed CLI version and platform, even offline outside
a Go project. Replace `@latest` with `@v0.2.0` to pin the
CLI. On Windows amd64, that build prints `gbl version v0.2.0 windows/amd64`.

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

Run the CLI in the package containing `func main()`. Discovery includes all
active non-test files in that package and recursively visits importable non-main
subpackages in the same module. Routes, clients, hooks, consumers, mappers and
transactions share this scope. Go build tags and platform constraints apply.

With `cmd/server/main.go` as the entry point, the CLI reads `cmd/server/routes.go`
and `cmd/server/orders/store.go`. It skips siblings such as `cmd/worker`, nested
modules and internal packages the entry package cannot import. If you previously
filtered discovery by directory or filename, review the newly included
declarations before deploying. The CLI ignores legacy selection comments.

A single `// @Group("/users")` above a package declaration
prefixes all routes in that package. Each prefix and route must start
with `/` and contain a nonempty segment, even when combined. For example,
`@Get("/{id}")` becomes `/users/{id}`. Export handlers outside the main package.

The CLI checks annotation syntax and placement, handler visibility, the leading
slash and nonempty path of each directive. It rejects multiple results and
variadic handlers. At startup, `gbl.Run()` validates the complete paths, route
conflicts, handler types and binding plans before listening. A successful build
or a test that never starts the application can still miss a route conflict.

## Optional route documentation

The CLI records these comments in the generated route table. The
[Swagger adapter](https://github.com/gblgo/contrib/tree/main/swagger)
uses the metadata at startup. Unannotated routes still work.

```go
// @Operation("Find user")
// @Description("Look up one user by number.")
// @Tag("Users")
// @Param("id", "User number", "1001")
// @Response(200, "Found")
// @Get("/users/{id}")
func user(id int64) User { return User{Id: id} }
```

Repeat `@Tag` for distinct groups and `@Response` for distinct statuses.
The third `@Param` argument is an optional quoted example. `@Hidden`
omits a route from documentation only. Field tags such as
`doc:"User number" example:"1001"` work without `json` tags. Use a
matching GBL core when generating annotated routes.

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
`users.GetUser(id)` inherits the live context on the handler goroutine.
An explicit context such as `users.CreateUser(c.Context(), user)` takes
precedence. Detached tasks use the client timeout. When the OpenTelemetry
adapter is imported in the scanned source the CLI also captures trace
parents for supported tasks without requiring a header hook.
Methods return `error` or `(T, error)`.
Client methods stay separate from incoming routes and their
`@Group` prefixes. Export the variable, methods and data types in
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
Use matching GBL core, CLI and client versions. With a matching hook, GBL
clones inbound headers once per matched request before middleware runs.
All calls on the same goroutine share this read-only snapshot, including
interface calls and stored function values. Write only to `req.Header`.
An independent background call gets a nil `in`.

Keep the package variable and call it from any business function. Neither
the handler nor the service needs a context parameter for header access.

```go
// @Get("/orders/{id}")
func getOrder(id int64) {
    go loadUser(id)
}

func loadUser(id int64) {
    _, _ = users.GetUser(id)
}
```

The CLI edits only the build overlay. It captures a snapshot reference at
native `go` statements and direct calls to `sync.WaitGroup.Go`,
`time.AfterFunc` and `context.AfterFunc` in active application files. The
receiver and arguments are evaluated in the caller. The snapshot remains
available after the response finishes. Helpers under the application
directory in the same module participate even when they declare no routes.

### Worker pools

`@Async` captures a snapshot for the submitted callback. The queue owns
execution. `@Worker` keeps the worker loop detached from the request that
started it. The [working example](https://github.com/gblgo/examples/tree/main/microservices/governance/order-service)
uses both annotations on a custom job queue. The snapshot can carry
headers and a trace parent. Cancellation, deadlines and transactions
stay with the original request.

Keep using the existing submit call. The CLI captures the submitting
request for each task, even if a different request created the pool.
The task can run after the response. A background submission sees no
inbound headers. Each invocation restores the previous binding on exit,
including when the task panics.

```go
pool.Submit(func() {
    _, _ = users.GetUser(id)
})
```

With a matching hook, these forms work without extra annotations.

- A method named `Submit` accepting one `func()` or `func() error` and
  returning nothing, `bool` or `error`. Local implementations bind the task
  at method entry. For external methods the CLI wraps direct calls and
  simple local bindings such as `submit := pool.Submit` that are never
  reassigned and whose address never escapes.
- Direct calls to `ants.Submit`, `errgroup.Group.Go` and
  `errgroup.Group.TryGo`. GBL imports neither library.
- Sending a task on a channel of `func()` or `func() error`. A worker
  launched directly with `go` or `sync.WaitGroup.Go` that ranges over
  such a channel or receives from one in a `for {}` loop starts without
  the creator's headers.

For another queue API, annotate its local function or method once. It
must have exactly one named task parameter of a supported type. Use
`@Worker` on a dedicated consumer with a different loop structure and
launch it directly, for example with `go runWorker()`.

```go
// @Async
func enqueue(priority int, task func()) {
    queue.Push(priority, task)
}

// @Worker
func runWorker() {
    for {
        task := queue.Pop()
        task()
    }
}
```

An identifier sent through a channel, a dynamically selected external submit
function, or an arbitrary goroutine created inside a dependency has
no automatic handoff. For other APIs use `requestscope.Wrap(task)` or
`requestscope.WrapErr(task)` from `github.com/gblgo/gbl/requestscope`.
Long-lived tasks retain their snapshot until they exit. Projects without
matching hooks skip both request binding and async edits.

## Mappers and transactions

Use `gbl run`, `gbl build`, or `gbl test` to generate database adapters in
the build overlay. Declare them in the entry package or its subpackages. No
generated file is written into your source tree. Plain Go commands ignore
annotations and leave uninitialized interface variables nil.

Declare a package variable of type `orm.BaseMapper[User, int64]` for CRUD.
For custom SQL, declare an `@Mapper` interface and its package variable in
the same file. Methods use `@Select`, `@Insert`, `@Update`, or `@Delete`
with named parameters such as `@id`. Quoted SQL text, comments and MySQL
system variables do not declare parameters. The CLI binds each occurrence
in statement order, including repeated names and adjacent operators such
as `@id+@id`. Values stay in driver arguments. A parameter declared as
`[]byte` or `[]uint8` binds as one binary value in `VALUES (@data)` or
`hex(@data)`. Use `IN (@ids)` for list expansion. A method without an error result
panics on SQL failure. A method returning an error lets the caller handle it.

Apply `@Transactional` or `@GlobalTransactional(timeout="30s")` to an
ordinary package function with named parameters. The wrapper passes
the final error result to GORM or Apache Seata. The CLI checks Go type
identity, including aliases such as `type Failure = error`. Put the error
last. Unresolved result types stop generation. Panics propagate after
rollback. Keep database work synchronous. See the [GORM example](../examples/microservices/database)
and the [Seata example](../examples/microservices/seata).

## Seata TCC

Place `// @TCC("inventory.reserve")` on a non-generic struct. The build overlay
registers a pointer to its zero value using `seata.RegisterTCC`. Implement
`Prepare`, `Commit` and `Rollback` as shown in the [TCC service](https://github.com/gblgo/examples/tree/main/microservices/seata/tcc-service).
The CLI also imports scanned subpackages that only declare actions. The struct may be package-private. The compiler checks the callback signatures. Use `seata.Try` inside
`@GlobalTransactional` and propagate every failure.

If the action needs a custom constructor, remove the annotation and register the instance manually before startup.

## RocketMQ consumers

Import `github.com/gblgo/contrib/mq/rocketmq` in the application. Keep
a blank import if only the generated registration needs the package.
Configure `gbl.mq.rocketmq.enabled`, `endpoint` and `group`.

The CLI follows the adapter imported by active application files, including
aliased and blank imports. For annotation-only applications without an
explicit import, it checks the module requirements. The legacy
`github.com/gblgo/cloud-alibaba/rocketmq` module keeps its own registry
and `gbl.cloud.rocketmq` configuration. Choose one adapter per application
so the generated subscription and the running consumer use the same registry.

```go
// @Consumer("Orders")
func reserve(order Order) error {
    return reserveOnce(order.Id)
}
```

Use a package function with one JSON payload and an optional leading
`context.Context`. Return one `error`. A topic may be registered once
per application. Functions in subpackages must be exported.
The overlay calls `Subscribe` or `SubscribeContext` during initialization.
The handler signature and source file stay unchanged. A handler error,
panic or timeout leaves the message for broker redelivery.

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

Run `go vet ./...` here. If you have the local test files, run `go test ./...`.
Tests use temporary modules and loopback connections for the debug adapter.
To install a local build, use `go install ./cmd/gbl`.
