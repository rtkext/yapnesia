# OpenCode history in :stats

Read OpenCode v2's local SQLite messages through the existing read-only repository. Session totals cannot attribute usage to a date range or a model; the event table is empty on the verified v2.0.19 installation. Running the CLI or contacting a provider is not needed.

Use the model on the step and the session directory. Attribute settled assistant steps to their completion time; include compaction with its recorded creation time if no completion time exists. Include cached reads, cache writes and reasoning in historical totals. Only records with known cache accounting contribute to the cache ratio. Count subagent work, but skip a fork's copied rows, which OpenCode marks by appending the original sequence to the copied message ID. Do not mix the message-level totals with session counters.

Register the repository with the existing stats use case. Do not change the popup, session rates, account quotas, or OpenRouter key budget.
