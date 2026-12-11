# yapnesia

A terminal browser for your coding-agent history. Search old conversations, jump straight to the message or code block you need, and resume the session in its original project.

Browsing and search work offline against the history you already have. No account or model download is needed. Live account limits and OpenRouter billing are optional.

![Yapnesia session list alongside the selected conversation's Markdown preview](assets/dashboard_preview.png)

<details>
<summary>More screenshots</summary>

**Session statistics (`:stats`)**

![Token totals, cache hit rate, and usage by agent and project](assets/stats_preview.png)

**macOS quota widget**

![macOS quota widget showing remaining agent limits and reset times](assets/macos_menubar.png)

</details>

## Features

- **Local history:** browse sessions from multiple agents offline, including related sessions and subagent groups. A local index updates in the background without modifying provider history.
- **Search:** find sessions by title, project, or transcript text, or jump straight to matching passages with `:search`.
- **Terminal UI:** read Markdown and code in a resizable preview, follow links, and navigate with the keyboard or mouse. Configure columns, timestamps, and provider paths in `:config`.
- **Session actions:** resume a main session in its original project, copy its resume command, or explicitly delete it when the provider supports safe deletion.
- **Usage statistics:** see token totals and cache hit rates, with filters by period, model, agent, and project.
- **Account limits:** check provider quotas and optional OpenRouter balance in the terminal, or use the native macOS quota widget.

## Install

From this checkout with **Go 1.25.8 or later**, run:

```sh
make install
yapnesia
```

`make install` builds as your user and installs to `/usr/local/bin/yapnesia` by default. If the destination needs elevated permissions, it uses `sudo` only to install the files. To install without `sudo`, use a writable user prefix:

```sh
make install PREFIX="$HOME/.local"
export PATH="$HOME/.local/bin:$PATH"
yapnesia
```

Add the `export` line to your shell configuration if you want it to persist. Packagers can set `DESTDIR` to stage the files without writing to the system prefix or invoking `sudo`.

Use `make run` to try the TUI without installing, or `go install ./cmd/yapnesia` to install into your Go bin directory. The TUI runs on macOS and Linux; the native quota widget is macOS-only and requires a cgo build.

## Find a session

- Press **`/`** for quick text search. **Enter** searches the transcripts as well as titles and projects.
- Open **`:search`** for task-level results. Enter a query, use **Tab** to move between the search field, results, and matched episodes, and press **Enter** from the results to open the full transcript at the match.
- Use **`:p`** to toggle the Markdown preview. Press **Enter** on a session in the main list to resume it in its agent or copy the resume command.

| Command | What it shows |
| --- | --- |
| `:help` | Keyboard shortcuts and commands |
| `:config` | Provider paths, table columns, and activity timestamps |
| `:related` | Parent, subagent, and same-project sessions |
| `:stats` | Token totals and cache hit rates by agent and project |
| `:usage` | Account limits and reset times |
| `:q` | Exit |

`yapnesia usage` prints a one-shot quota report. On macOS with cgo, opening the TUI starts the [native quota widget](docs/usage.md#macos-quota-widget) in the background. Right-click its menu bar item to quit it.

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
