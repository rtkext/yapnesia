# OpenRouter account balance

The existing OpenRouter setting configures one key for the key budget only. Extend the same masked editor so the user can choose **API key** or **Management API key** before saving. Keep one active credential. An existing untyped key file and `OPENROUTER_API_KEY` still mean **API key**.

| Selected type | Read-only request | Display in `:quota` and the expanded macOS overview |
| --- | --- | --- |
| API key | [`GET /api/v1/key`](https://openrouter.ai/docs/api/api-reference/api-keys/get-current-api-key) | **OpenRouter key budget**: remaining key cap and reset period, or **no limit configured** |
| Management API key | [`GET /api/v1/credits`](https://openrouter.ai/docs/api/api-reference/credits/get-remaining-credits) | **OpenRouter account balance**: `total_credits - total_usage` in USD, including zero and negative values |

Save changes the active TUI reader immediately; the next `:quota` open uses it. No network request is made from the editor. A running daemon retains its startup key and type until restarted. Do not mix displays or reuse an earlier key's balance after a switch. Esc cancels both edits. Saving an empty value removes the local override and returns to `OPENROUTER_API_KEY`, if set, as before.

Keep the existing `~/.config/ass/openrouter.key` private file, mode `0600`, with atomic writes. Carry the type and token together so they cannot be mismatched by a partial save. The file is not encrypted. Never expose the secret in the TUI or diagnostics, guess its type from its prefix, or try a different endpoint after a failure. Send a management credential only to the fixed OpenRouter credits endpoint, with no redirects. Do not add a management environment override, low-balance alerts, or a new polling loop.

## Approaches

- **Selected:** one explicitly typed key. It extends the existing field and unambiguously chooses the billing metric and endpoint. Switching types means supplying the corresponding key; never reclassify the stored secret implicitly.
- **Not selected:** two separately saved keys and a metric switch. This would let both persist, but would add credential handling and UI without a requirement to display both.
