# Resume a session from the TUI

`:resume` and Enter on the session list open the same two-option popup for the selected session. Enter in the preview still opens its links. Use the arrows or `j`/`k` to select an action, Enter to confirm, and Esc to cancel without changing the selection.

- **Resume CLI** checks the working directory and executable, closes the Bubble Tea program, and then starts the provider CLI in the same terminal. Use the recorded project directory and inherit stdin, stdout, and stderr. The browser does not reopen when the child exits. A failed preflight keeps the popup open with an error.
- **Copy resume** copies a shell-ready `cd <project> && <command> <args>` line, safely quoting paths and arguments. It closes the popup but keeps the browser open. Copying does not depend on the executable being installed or the project directory currently existing.

## Approach

Define `ports.Cmd` for providers to build the resume command for a session, and register adapters through Fx. The resume use case resolves the adapter by session source; the TUI and CLI entrypoint do not choose provider commands. Codex uses `codex resume <id>`, Kimi Code uses `kimi --session <id>`, and OpenCode uses `opencode --session <id>`.

Pass the executable, arguments, and working directory as structured values. Run them directly, with no shell evaluation. A Bubble Tea suspend-and-resume action would leave the browser running, so hand off only after it has quit and restored the terminal. Use the existing popup renderer and clipboard command.

Missing metadata, unsupported providers, and records the provider cannot resume produce a visible explanation. In particular, do not pass Kimi Code's synthetic subagent ID to the CLI or silently substitute the parent session.
