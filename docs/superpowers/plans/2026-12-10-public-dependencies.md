# Remove private common modules

> **For agentic workers:** Preserve observable CLI and logging behavior; verify on a credential-free, cold module cache.

**Goal:** Build and test `ass` without any private Go repository, token, or secret mount.

**Architecture:** Keep the existing public Zap, CLI and env reader. Move the four logging settings to application config, construct Zap in infrastructure, and expose the existing env generators through local CLI handlers. Remove the unused obfuscation generator but keep the linker variables. Do not copy or vendor the private modules.

- [x] Cover CLI env-doc aliases and output paths, and Fx's configured logging contract.
- [x] Replace the private providers/commands with local code and remove the private modules and bootstrap credentials from Go, Docker and docs.
- [x] Verify a clean module download and build with no authentication, then the full race and PTY suites.

Verification: downloaded the public graph with an empty module cache and temporary home, `GOAUTH=off`, and VCS access disabled; then built and tested from that cache with network module lookup disabled. All 533 race-enabled tests and the PTY suite passed. The Linux/amd64 Docker image built without a secret and ran `/bin/ass --version` and `env-docs`. Generated environment documents match their checked-in copies.
