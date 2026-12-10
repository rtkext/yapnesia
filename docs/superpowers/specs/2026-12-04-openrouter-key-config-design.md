# OpenRouter API key in :config

The existing OpenRouter reader uses only `OPENROUTER_API_KEY` at process startup (`internal/infrastructure/openrouter/module.go`). Add an **OpenRouter → API key** row to the main `:config` screen so the same key can be configured for `:quota` and the expanded macOS widget without setting an environment variable.

Enter opens an empty, masked editor for replacing the key. Saving a blank value removes the saved key; Esc cancels. The row shows the source, not the value: **Saved locally**, **Environment**, **Not configured**, or **Cannot read saved key**. If the effective key changed, show **restart required**. The browser and daemon each use the key they resolved at startup and must each be restarted if running.

Use the saved key first. Only an absent saved key falls back to `OPENROUTER_API_KEY`. Reject an invalid or unsafe saved key without silently switching accounts. A failed key read must not block browsing history. Do not fetch anything when editing settings. Keep the existing request, polling and key-budget display; no account-wallet balance or management key.

## Approaches

- **Selected: private local file.** Store the key separately in `~/.config/ass/openrouter.key`, with mode `0600`. Use an atomic replacement. Works on macOS and Linux without new dependencies; it is not encrypted at rest. It stays out of `config.toml`, logs, and diagnostics.
- **macOS Keychain.** Keeps the key out of a plaintext file but needs separate macOS integration, and Linux would keep using the environment variable. Not selected.
