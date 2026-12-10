# yapnesia rename

> **For agentic workers:** Preserve behavior outside the name and application-owned paths. Verify with a clean build and tests.

**Goal:** Rename the public CLI and build outputs to `yapnesia` and give the GitHub README a short, source-first quickstart.

**Scope:** Rename the local Go module, command, application-owned settings/cache, and Docker image. Don't move the checkout, publish, choose a GitHub owner or license, or automatically copy credentials. Document manual migration from the old config path; preserve provider history paths and archived plans.

- [x] Pin the CLI name and cache location in existing entry-point tests.
- [x] Rename module, paths, build tooling, CLI, and native client identifiers together.
- [x] Write the README and move longer reference material into user and development guides.
- [x] Check module hygiene, race and PTY tests, CLI help, and documented build paths.

Verification: Go module tidy, race tests, POSIX PTY tests, source installation, generated env documentation, and Linux/amd64 Docker build and version check passed. The migration example was tested with both a missing and a populated destination.
