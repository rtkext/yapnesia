# Bekko retrieval experiment

Compare the pinned Bekko Static Embedding INT8 64d and 128d exports on the same synthetic bilingual technical history. The integration test writes real session-index snapshots, reads normalized visible messages through the production repository, and sends those to a test-only ONNX runner. The runner persists message vectors in a disposable SQLite index and ranks stored rows by cosine similarity, retaining scoped session, revision, message ordinal and role.

Use the same labeled paraphrases, unrelated messages and hard negatives for both exports. Report top-1/top-3, MRR, model load/index time, query time and peak process RSS in independent runs. Assert integration contracts, not timings or an assumed winner. The experiment is opt-in and offline once the weights and Python dependencies are available. No production search behavior, database schema, or dependencies change.
