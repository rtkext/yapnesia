#!/usr/bin/env python3
"""Run the real browser against an isolated, synthetic set of agent sessions."""

import argparse
import json
import os
import sqlite3
import subprocess
import tempfile
from datetime import datetime, timedelta, timezone
from pathlib import Path
from random import Random


DEFAULT_SESSIONS = 1500
MAX_SESSIONS = 50_000

# Handwritten recent sessions keep the first screen recognizable at any scale.
SESSIONS = (
    ("Codex", "orbit", "Trace the slow build", """### Cache dependency graph

The second build was hashing generated files. The cache key now uses only source files and the lockfile.

```go
key := cache.Key(sourceDigest, lockfileDigest)
```

- **Cold build:** 4.2s
- **Warm build:** 340ms
- Added a regression test for generated files.

See [the cache notes](docs/cache.md) for what belongs in the key."""),
    ("Kimi Code", "lumen", "Review the theme tokens", "The warning color now has a distinct dark-mode token. The remaining variants can share the same palette."),
    ("OpenCode", "relay", "Test retries under load", "Capped retries at three and added a test that cancels an in-flight retry when the client disconnects."),
    ("Codex", "orbit", "Make artifact names stable", "Artifact names now use the target triple rather than the order in which jobs finish."),
    ("Kimi Code", "meadow", "Tighten the import preview", "The preview shows valid rows and explains why each rejected row was skipped."),
    ("OpenCode", "jetty", "Profile the SQLite index", "A covering index avoids a table scan for the newest sessions. The query now reads one page at a time."),
    ("Codex", "lumen", "Fix keyboard focus order", "Tab now reaches the search results before the toolbar. Escape restores focus to the search field."),
    ("Kimi Code", "relay", "Compare queue strategies", "A bounded queue makes overload visible without letting memory grow with the number of requests."),
    ("OpenCode", "meadow", "Test date range filters", "Added cases for the first and last day of the range and for an empty result."),
    ("Codex", "jetty", "Explain the release checklist", "Documented the staging test, changelog update, and package verification in a single checklist."),
    ("Kimi Code", "orbit", "Audit the build cache key", "Source files and the dependency lockfile are enough. Paths to temporary build output should not affect the key."),
    ("OpenCode", "lumen", "Benchmark list rendering", "The renderer now formats only the visible rows. Resize and navigation are within the same frame budget."),
    ("Codex", "meadow", "Keep CSV headings in order", "The export now preserves the order chosen in settings, even when optional columns have no values."),
    ("Kimi Code", "jetty", "Add an offline startup check", "The test starts the app in an empty temporary home with networking unavailable."),
    ("OpenCode", "relay", "Preserve request IDs in logs", "A retry now carries the original request ID, so all attempts can be traced as one operation."),
)

PROJECTS = (
    ("orbit", 24, ("artifact cache", "build scheduler", "release bundles")),
    ("relay", 18, ("retry queue", "request router", "worker pool")),
    ("lumen", 15, ("theme editor", "keyboard shortcuts", "results list")),
    ("jetty", 13, ("search index", "database migrations", "snapshot tool")),
    ("meadow", 10, ("CSV import", "report exporter", "date filters")),
    ("switchyard", 8, ("batch processor", "job dashboard", "event history")),
    ("fieldnotes", 6, ("Markdown preview", "file browser", "link picker")),
    ("driftwood", 4, ("document cache", "sync worker", "conflict dialog")),
    ("lantern", 2, ("log viewer", "status page", "startup checks")),
)

TASKS = (
    ("Profile the {topic}", "The {topic} did unnecessary work on every refresh. I moved it behind a cache keyed by the inputs and measured the steady-state path."),
    ("Cover edge cases in the {topic}", "The new {topic} tests exercise empty input, a single item, and cancellation halfway through a batch."),
    ("Simplify the {topic}", "The {topic} now uses one path for the first item and later items. The caller still distinguishes an empty result from an error."),
    ("Document the {topic}", "I documented the defaults, added an example with two records, and described how to check the output without contacting a remote service."),
    ("Review the {topic}", "The {topic} updates the visible state before its write succeeds. Move the state update after the write so a failed operation leaves the previous result visible."),
    ("Handle cancellation in the {topic}", "The {topic} now stops between items and releases its resources before returning. It keeps entries that were already saved."),
    ("Make the {topic} deterministic", "The {topic} sorts ties by stable ID, so two runs with the same input produce the same result."),
    ("Improve errors in the {topic}", "The {topic} distinguishes missing input from malformed input. Both errors give the caller enough context to fix the problem."),
)

MODELS = {
    "Codex": ("gpt-demo", "gpt-demo-mini"),
    "Kimi Code": ("kimi-demo", "kimi-demo-fast"),
    "OpenCode": ("quartz-demo", "quartz-demo-lite"),
}


def transcripts(count, latest, rng):
    for i, (agent, project, title, response) in enumerate(SESSIONS[:count]):
        turns = [("user", title), ("assistant", response)]
        if i == 0:
            turns.extend([("user", "Does it still invalidate correctly?"),
                          ("assistant", "Yes. Editing a source file or the lockfile still forces a rebuild.")])
        yield agent, project, latest - timedelta(minutes=i * 21), turns

    older = max(0, count - len(SESSIONS))
    project_weights = [row[1] for row in PROJECTS]
    for i in range(older):
        agent = rng.choices(tuple(MODELS), weights=(54, 28, 18))[0]
        project, _, topics = rng.choices(PROJECTS, weights=project_weights)[0]
        topic = rng.choice(topics)
        title, response = rng.choice(TASKS)
        turns = [("user", title.format(topic=topic)), ("assistant", response.format(topic=topic))]
        if rng.random() < 0.65:
            turns.extend([("user", "What did you use to verify the change?"),
                          ("assistant", f"I ran the {topic} tests against a local fixture and checked the result after a fresh start.")])
        # Spread the older sessions across the window while keeping the handwritten set first.
        age = timedelta(hours=8) + timedelta(days=89, hours=15) * (i / max(1, older - 1))
        yield agent, project, latest - age, turns


def usage(rng, turns):
    for role, _ in turns:
        if role == "assistant":
            total_input = rng.randint(55_000, 360_000)
            cached = total_input * rng.randint(76, 99) // 100
            yield total_input - cached, cached, rng.randint(600, 12_000)


def write(path, text):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")


def jsonl(records):
    return "".join(json.dumps(record) + "\n" for record in records)


def codex(home, ident, project, when, turns, model, counters):
    stamp = when.isoformat()
    records = [{"type": "session_meta", "timestamp": stamp,
                "payload": {"id": ident, "cwd": str(project), "timestamp": stamp}},
               {"type": "turn_context", "timestamp": stamp, "payload": {"model": model}}]
    for seq, (role, text) in enumerate(turns):
        kind = "input_text" if role == "user" else "output_text"
        records.append({"type": "response_item", "timestamp": stamp,
                        "payload": {"type": "message", "role": role, "content": [{"type": kind, "text": text}]}})
        if role == "assistant":
            fresh, cached, output = next(counters)
            records.append({"type": "token_usage_record", "timestamp": stamp, "payload": {
                "thread_id": ident, "response_id": f"{ident}-{seq}", "usage": {
                    "input_tokens": fresh + cached, "cached_input_tokens": cached,
                    "output_tokens": output, "total_tokens": fresh + cached + output,
                },
            }})
    journal = home / ".codex" / "sessions" / f"rollout-{ident}.jsonl"
    write(journal, jsonl(records))
    os.utime(journal, (when.timestamp(), when.timestamp()))


def kimi(home, ident, project, stamp, turns, model, counters, index):
    relative = f"sessions/demo/{ident}"
    target = home / ".kimi-code" / relative
    index.append({"sessionId": ident, "sessionDir": relative, "workDir": str(project)})
    write(target / "state.json", json.dumps({"title": turns[0][1], "createdAt": stamp, "updatedAt": stamp}))
    records = []
    for role, text in turns:
        records.append({"type": "context.append_message", "time": stamp, "message": {"role": role, "content": text}})
        if role == "assistant":
            fresh, cached, output = next(counters)
            records.append({"type": "usage.record", "time": stamp, "agentId": "main", "usageScope": "turn",
                            "model": model, "usage": {"inputOther": fresh, "inputCacheRead": cached, "output": output}})
    write(target / "agents/main/wire.jsonl", jsonl(records))


def opencode(db, ident, project, stamp, turns, model, counters):
    model_info = {"providerID": "demo", "id": model}
    db.execute("INSERT INTO session_v2 VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
               (ident, None, str(project), turns[0][1], json.dumps(model_info), stamp, stamp, None))
    for seq, (role, text) in enumerate(turns):
        data = {"content": [{"type": "text", "text": text}]}
        if role == "assistant":
            fresh, cached, output = next(counters)
            data.update(model=model_info, time={"completed": stamp},
                        tokens={"input": fresh, "output": output, "cache": {"read": cached, "write": 0}})
        db.execute("INSERT INTO session_message VALUES (?, ?, ?, ?, ?, ?, ?)",
                   (f"{ident}-{seq}", ident, role, seq, stamp, stamp, json.dumps(data)))


def seed(home, count):
    write(home / ".config/yapnesia/config.toml", '''[table]
columns = ["agent", "session", "project", "date", "size"]
date_format = "Jan 02 15:04"
preview_visible = true

[widget]
enabled = false
''')
    write(home / "projects/orbit/docs/cache.md", "# Cache keys\n\nHash source files and the lockfile. Ignore generated output.\n")
    path = home / ".local/share/opencode/opencode.db"
    path.parent.mkdir(parents=True)
    index = []
    db = sqlite3.connect(path)
    try:
        with db:
            db.executescript('''
                CREATE TABLE session_v2(id TEXT PRIMARY KEY, parent_id TEXT, directory TEXT,
                    title TEXT, model TEXT, time_created INTEGER, time_updated INTEGER, fork_session_id TEXT);
                CREATE TABLE session_message(id TEXT PRIMARY KEY, session_id TEXT, type TEXT,
                    seq INTEGER, time_created INTEGER, time_updated INTEGER, data TEXT);
                CREATE INDEX session_message_seq ON session_message(session_id, seq);
            ''')
            latest = datetime.now(timezone.utc).replace(second=0, microsecond=0) - timedelta(minutes=5)
            rng = Random(21)
            for i, (agent, project, when, turns) in enumerate(transcripts(count, latest, rng)):
                ident = f"demo-{i:05}"
                project = home / "projects" / project
                project.mkdir(parents=True, exist_ok=True)
                stamp = int(when.timestamp() * 1000)
                model = rng.choices(MODELS[agent], weights=(3, 1))[0]
                counters = usage(rng, turns)
                if agent == "Codex":
                    codex(home, ident, project, when, turns, model, counters)
                elif agent == "Kimi Code":
                    kimi(home, ident, project, stamp, turns, model, counters, index)
                else:
                    opencode(db, ident, project, stamp, turns, model, counters)
    finally:
        db.close()
    write(home / ".kimi-code/session_index.jsonl", jsonl(index))


def session_count(value):
    count = int(value)
    if not 1 <= count <= MAX_SESSIONS:
        raise argparse.ArgumentTypeError(f"must be between 1 and {MAX_SESSIONS:,}")
    return count


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path, help="path to the built yapnesia executable")
    parser.add_argument("--sessions", type=session_count, default=os.getenv("DEMO_SESSIONS", str(DEFAULT_SESSIONS)),
                        help=f"number of sessions (default: {DEFAULT_SESSIONS:,}; see DEMO_SESSIONS)")
    args = parser.parse_args()
    binary = args.binary.resolve(strict=True)
    with tempfile.TemporaryDirectory(prefix="yapnesia-demo-") as tmp:
        home = Path(tmp)
        seed(home, args.sessions)
        # Do not let the app inherit real history overrides, credentials or runnable provider CLIs.
        env = {key: os.environ[key] for key in ("TERM", "COLORTERM", "NO_COLOR", "TERM_PROGRAM") if key in os.environ}
        env.update(HOME=tmp, USERPROFILE=tmp, PATH=str(home / "bin"),
                   XDG_CACHE_HOME=str(home / ".cache"), LOCALAPPDATA=str(home / ".cache"), TZ="UTC")
        return subprocess.run([binary], env=env, cwd=home).returncode


if __name__ == "__main__":
    raise SystemExit(main())
