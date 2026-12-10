# Codex quota screen

`:quota` opens a Codex account quota view. It reads once on open and once per minute while visible. Esc exits without changing the session selection or search.

Follow Agent Sessions' live-source order: read Codex's existing OAuth access token for the ChatGPT usage request, then use `codex app-server` account rate limits if the first source fails. Do not retry through the app server after HTTP 429; honor Retry-After with a five-minute minimum. If live sources are unavailable, show the latest bounded JSONL observation as historical. Do not launch an interactive `/status` session.

Show remaining percent and time until reset for the reported `5h`, `7d`, and monthly windows, with the source and observation time. Resolve the slots by reported window duration; a known Free plan can also identify an otherwise unlabelled lone monthly window. An omitted slot is not zero. Keep a newer reading visible on transient failure and label it as such.

The application depends on a provider-neutral quota port. Codex owns credential loading, transports and normalization. No credentials enter UI or logs. Tests use synthetic responses and a fake CLI.
