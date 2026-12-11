# Development

[Back to the README](../README.md)

For optional logging configuration, see [the environment variable reference](../ENV.md).

Dependencies are public. To use the optional Go proxy mirror with a fallback, set `GOPROXY='https://goproxy.cn|https://proxy.golang.org'`.

## Checks

```bash
go test -mod=readonly -race ./...
make test-terminal
make bench                              # time and allocations per operation
make bench BENCHFLAGS='-benchtime=100ms'  # quick smoke run
```

`test-terminal` requires Python 3 and a POSIX PTY (macOS or Linux), not a GUI. It runs the built CLI with a synthetic journal and isolated home, checks Unicode list and preview output under no-color, ANSI 256 and truecolor profiles, and checks resize and terminal cleanup after `:q`. It also exercises historical search against synthetic local history. The truecolor profile also exercises Unicode core mode negotiation. It does not test font rendering or Kitty image placement in a graphical emulator.

In a graphical macOS session, run `python3 scripts/test_widget.py ./yapnesia` against a cgo build to check automatic launch, duplicate starts, PID tracking, detachment, shutdown, and the persisted opt-out. The smoke test uses a temporary home. Verify left-click details and right-click **Quit Yapnesia Widget** separately in the menu bar, including on a notched display.

The benchmarks separate loading catalogs of up to 100,000 sessions from drawing and navigating the visible rows. The SQLite suite exercises a temporary index with synthetic data, including the first catalog page, full reads, transcript access and incremental updates. Timing has no CI pass/fail threshold; compare runs on the same machine and Go version.

### Screenshot demo

With Python 3 installed, run `make demo` to open 1,500 fictional English-language sessions from Codex, Kimi Code, and OpenCode. The full set spans 90 days. Press `gg` once the list has loaded to show the featured Markdown transcript. Open `:stats` for token totals, cache hit rate, and breakdowns by agent and project. The model and date filters use the same local index as your regular history. Give the index a moment to finish if the popup is still showing partial data.

Use `make demo DEMO_SESSIONS=10000` for a larger catalog or `make demo DEMO_SESSIONS=15` for a compact screenshot. Counts from 1 to 50,000 are accepted. A terminal at least 120 columns wide leaves room for the list and preview side by side.

The demo generates all data in a temporary home and cache. It never reads real agent history, does not inherit provider paths or credentials, and disables the native widget. Quit with `:q` to remove the demo data.

### Episode search baseline

Run the lexical/structural baseline against the [labeled bilingual fixture](../internal/infrastructure/sessionindex/testdata/episode_baseline.json):

```sh
go test -mod=readonly ./internal/infrastructure/sessionindex -run '^$' -bench '^BenchmarkEpisodeBaseline$' -benchmem
```

### Bekko semantic retrieval experiment

`make test-bekko` is an opt-in macOS/Linux integration test, not an application feature. It reads visible messages from real session-index snapshots made from a synthetic Russian/English fixture. Each INT8 model runs in a separate CPU process, builds a temporary SQLite vector index, and reports top-1/top-3, MRR, timing, and peak process RSS. It also checks that the index preserves the source, store, transcript revision, ordinal and role of each message, and excludes tools and system context. Paraphrase quality and performance are measurements, not hard thresholds.

One-time setup (tested with Python 3.11):

```bash
work=$(mktemp -d)
python3.11 -m venv "$work/venv"
"$work/venv/bin/python" -m pip install numpy==2.4.6 tokenizers==0.23.3 onnxruntime==1.32.0
mkdir "$work/models"
base=https://huggingface.co/hotchpotch/bekko-static-embedding-v1/resolve/c18167b8f244c1bc6de21ce9b710bac8a29c4615
curl -fLsS "$base/tokenizer.json" -o "$work/models/tokenizer.json"
for dim in 64 128; do
    curl -fLsS "$base/onnx/model_int8_dim$dim.onnx" -o "$work/models/model_int8_dim$dim.onnx"
done
BEKKO_MODEL_DIR="$work/models" BEKKO_PYTHON="$work/venv/bin/python" make test-bekko
```

The test verifies the three artifact checksums and runs offline after setup, without Hugging Face model code or live history. The RSS figures include the Python and ONNX runtimes; they do not predict the footprint of a Go implementation.

## Project layout

- `cmd/yapnesia` and `internal/entrypoint`: command-line, terminal, and macOS interfaces.
- `internal/application` and `internal/domain`: use cases, ports, and shared data types.
- `internal/infrastructure`: provider adapters, local settings, and SQLite projections.
- `pkg/tui`: reusable terminal components.

The [historical plans](superpowers/) describe earlier snapshots and may refer to the former project name.

## Redistribution

Include [LICENSE](../LICENSE) when distributing Yapnesia source or binaries. Keep any notices required for the dependencies and assets included in your distribution. The Docker image includes the project license and [provider artwork notices](../internal/infrastructure/LOGO_NOTICES.txt) under `/usr/share/licenses/yapnesia/`; those files do not replace the notices for other bundled components.
