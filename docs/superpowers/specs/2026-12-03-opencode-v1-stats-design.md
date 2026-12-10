# OpenCode V1 SQLite in :stats

Detect the storage format of the selected SQLite file. Do not rely on the installed binary's version: the database can belong to a different installation, and late V1 schemas may already contain a `session_message` table. A complete V2 table pair takes precedence over V1 tables in the same file. Do not merge the two histories.

Read V1 `step-finish` parts using their assistant message's provider/model and the session directory. Fall back to the assistant's counters and completion time only when it has no recorded usage parts. V1 forks keep the original message creation time, so usage from messages older than their owning session is not new work. Cap the step timestamp at the recorded completion time when a migration stamped the part later. Prefer a consistent reported V1 total, since older releases may include reasoning inside output.

Scope: SQLite history in `:stats`. Keep V2 catalog, transcripts, resume and rates unchanged. Pre-1.2.0 JSON and V1 catalog features are not included. No CLI subprocess, credential access, or database migrations.
