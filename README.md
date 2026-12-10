# yapnesia

A terminal browser for your coding-agent history. Search old conversations, jump straight to the message or code block you need, and resume the session in its original project.

Browsing and search work offline against the history you already have. No account or model download is needed. Live account limits and OpenRouter billing are optional.

## Build and run

From this checkout, with **Go 1.25.8 or later**:

```sh
go build -mod=readonly -o yapnesia ./cmd/yapnesia
./yapnesia
```

Use `go install ./cmd/yapnesia` to install the command into your Go bin directory. Build dependencies are public. The terminal UI runs on macOS and Linux; the native quota widget is macOS-only and requires cgo.

## Find a session

- Press **`/`** for quick text search. **Enter** searches the transcripts as well as titles and projects.
- Open **`:search`** for task-level results. Enter a query, use **Tab** to move between the search field, results, and matched episodes, and press **Enter** from the results to open the full transcript at the match.
- Use **`:p`** to toggle the Markdown preview. Press **Enter** on a session in the main list to resume it in its agent or copy the resume command.

| Command | What it shows |
| --- | --- |
| `:config` | Provider paths, table columns, and activity timestamps |
| `:related` | Parent, subagent, and same-project sessions |
| `:stats` | Token totals and cache hit rates by agent and project |
| `:usage` | Account limits and reset times |
| `:q` | Exit |

`yapnesia usage` prints a one-shot quota report. `yapnesia daemon` opens the native macOS notch or menu bar widget.

## Supported agents

| Agent | Browse and search | Resume | Account limits |
| --- | :---: | :---: | :---: |
| Codex | ✓ | ✓ | ✓ |
| Kimi Code | ✓ | ✓ | ✓ |
| OpenCode | ✓ | ✓ | — |
| Antigravity CLI | ✓ | ✓ | ✓ |
| Antigravity Desktop | ✓¹ | — | —² |

¹ Transcript preview and search depend on which local records the agent exposes.

² For shared sign-ins, Desktop activity can activate the Antigravity CLI quota badge.

Resume requires the provider's CLI and an accessible history store.

## Documentation

- [Usage and configuration](docs/usage.md), including [migration from `ass`](docs/usage.md#upgrading-from-ass)
- [Development, benchmarks, and integration tests](docs/development.md)
- [Third-party icon notices](internal/infrastructure/LOGO_NOTICES.txt)

Session browsing is read-only. The optional `:delete` command requires confirmation and only supports verified sessions that the provider's own CLI can delete.

## License

Yapnesia's own source code and documentation are available under the [MIT License](LICENSE).
Third-party dependencies and provider artwork are not relicensed by this project. See the [provider artwork notices](internal/infrastructure/LOGO_NOTICES.txt) for attribution and upstream notices.
