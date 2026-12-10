# Daemon usage widget implementation

Implement the [approved design](../specs/2026-12-07-daemon-usage-widget-design.md) on the current branch; do not commit or change the reference repo.

- [x] Move collection to `internal/application/usecases/daemon_usage.go`. Use one publisher and independently cancellable, throttled reads. Test Idle, explicit reads, retained observations, independent delivery and shutdown with fake readers and ticks.
- [x] Wire the collector in `internal/entrypoint/cli`. Change `menubar` to consume typed snapshots and send two one-shot refresh intents. Keep quota window selection and quota/Alt formatting in the presenter. Test idle fallback, staleness and recovery to active ranking.
- [x] Replace virtual notch rendering with one floating surface in the visible frame. Verify stable display selection, fallback and return with synthetic layouts, then build the macOS binary.
- [x] Run the targeted tests, full race suite, vet, build and whitespace checks. Report hardware checks separately.

Verification: build, vet, and the full race suite passed. Synthetic AppKit checks exercised the notch and floating shapes without opening the real daemon. Display removal and return were covered by the Go placement tests; physical disconnect/reconnect was not exercised.
