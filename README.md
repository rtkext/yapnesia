# ass — Agent Session

Go scaffold for a terminal (TUI) application. The interactive interface is not implemented yet; no external services are required.

## Run locally

Use Go 1.25.5 or later and ensure you have access to the private Go modules on `git.p.rtsl.onl`.

```bash
export GOPRIVATE=git.p.rtsl.onl
go mod download
make run
```

The scaffold starts without opening an interface. Press Ctrl+C to stop it. Run `go run ./cmd/ass --help` to see the CLI commands.

See [ENV.md](ENV.md) for the optional logging settings. For example, use `LOG_LEVEL=debug make run` to enable debug logging.
