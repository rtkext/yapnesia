"""Offline evaluation runner for TestBekkoSemanticIndex; never used by yapnesia."""

import hashlib
import json
from pathlib import Path
import resource
import sqlite3
import statistics
import sys
import time
from contextlib import closing

import numpy as np
import onnxruntime as ort
from tokenizers import Tokenizer


# hotchpotch/bekko-static-embedding-v1 at c18167b8f244c1bc6de21ce9b710bac8a29c4615
SHA256 = {
    "tokenizer.json": "308823060352e35bf9fff6b42ef343f31cc68fa800e284568cc44e9cc0f70a73",
    "model_int8_dim64.onnx": "a57cd93dea813cb2721ca699891c65c52d6112fdd4850d14b578b433b9b8503e",
    "model_int8_dim128.onnx": "b848886b593c3b00e99815482ac1e963f93f194ed087390c2ee769d14206e1ab",
}


def checked_asset(root, name):
    path = root / name
    with path.open("rb") as asset:
        digest = hashlib.file_digest(asset, "sha256").hexdigest()
    if digest != SHA256[name]:
        raise ValueError(f"{path}: wrong SHA-256; use the pinned Bekko revision")
    return path


def peak_rss_mib():
    rss = resource.getrusage(resource.RUSAGE_SELF).ru_maxrss
    return rss / (1024 * 1024 if sys.platform == "darwin" else 1024)


def message_key(message):
    return tuple(message[field] for field in ("Source", "Store", "Session", "Revision", "Ordinal", "Role"))


def probe(root, dim, db_path, fixture):
    tokenizer_path = checked_asset(root, "tokenizer.json")
    model_path = checked_asset(root, f"model_int8_dim{dim}.onnx")
    messages, queries = fixture["Messages"], fixture["Queries"]
    if not messages or not queries:
        raise ValueError("the experiment needs a populated fixture")

    rss_before_load = peak_rss_mib()
    started = time.perf_counter()
    tokenizer = Tokenizer.from_file(str(tokenizer_path))
    tokenizer.no_padding()
    opts = ort.SessionOptions()
    opts.intra_op_num_threads = 1
    runtime = ort.InferenceSession(str(model_path), sess_options=opts, providers=["CPUExecutionProvider"])
    load_ms = 1000 * (time.perf_counter() - started)

    def embed(texts):
        encoded = tokenizer.encode_batch(texts, add_special_tokens=False)
        inputs = np.zeros((len(encoded), max(len(item.ids) for item in encoded)), dtype=np.int64)
        mask = np.zeros_like(inputs)
        for i, item in enumerate(encoded):
            inputs[i, :len(item.ids)] = item.ids
            mask[i, :len(item.ids)] = 1
        vectors = runtime.run(["sentence_embedding"], {"input_ids": inputs, "attention_mask": mask})[0]
        if vectors.shape != (len(texts), dim) or vectors.dtype != np.float32:
            raise ValueError(f"unexpected tensor: {vectors.shape} {vectors.dtype}")
        norms = np.linalg.norm(vectors, axis=1, keepdims=True)
        if not np.isfinite(norms).all() or (norms == 0).any():
            raise ValueError("invalid vector in retrieval fixture")
        return vectors / norms

    started = time.perf_counter()
    with closing(sqlite3.connect(db_path)) as db, db:
        db.execute("""CREATE TABLE vectors (
            source TEXT, store TEXT, session TEXT, revision TEXT,
            ordinal INTEGER, role TEXT, vector BLOB NOT NULL,
            PRIMARY KEY (source, store, session, revision, ordinal)
        ) WITHOUT ROWID""")
        for i in range(0, len(messages), 16):
            batch = messages[i:i+16]
            vectors = embed([message["Text"] for message in batch])
            db.executemany("INSERT INTO vectors VALUES (?, ?, ?, ?, ?, ?, ?)", (
                (*message_key(message), vector.astype("<f4", copy=False).tobytes())
                for message, vector in zip(batch, vectors, strict=True)
            ))
    index_ms = 1000 * (time.perf_counter() - started)

    with closing(sqlite3.connect(db_path)) as db:
        rows = db.execute("""SELECT source, store, session, revision, ordinal, role, vector
                         FROM vectors ORDER BY source, store, session, revision, ordinal""").fetchall()
    keys = [row[:-1] for row in rows]
    if set(keys) != {message_key(message) for message in messages} or len(keys) != len(messages):
        raise ValueError("persisted vectors lost message provenance")
    if any(key[2] == "noise" or key[-1] not in ("user", "assistant") for key in keys):
        raise ValueError("tool output or system context entered the vector index")
    matrix = np.stack([np.frombuffer(row[-1], dtype="<f4") for row in rows])

    def search(text):
        scores = matrix @ embed([text])[0]
        return [keys[i] for i in np.argsort(-scores, kind="stable")]

    # Validate that the intended backend and persisted rows find an original
    # message. Paraphrase quality below is measured, not assumed.
    original = messages[0]
    if search(original["Text"])[0] != message_key(original):
        raise ValueError("verbatim control did not find the original indexed message")

    groups = {}
    timings = []
    for query in queries:
        matches = [key for key in keys if (key[1], key[2], key[4], key[5]) ==
                   (query["store"], query["session"], query["ordinal"], query["role"])]
        if len(matches) != 1:
            raise ValueError(f"query labels must identify a single visible message: {query}")
        started = time.perf_counter()
        ranked = search(query["text"])
        timings.append(1000 * (time.perf_counter() - started))
        rank = ranked.index(matches[0]) + 1
        groups.setdefault(query["group"], []).append(rank)
        top = ranked[0]
        print(f'{query["group"]} expected={query["session"]}:{query["ordinal"]} rank={rank} '
              f'top={top[1]}/{top[2]}:{top[4]}[{top[5]}]')
    ranks = [rank for group in groups.values() for rank in group]
    for group, result in [*groups.items(), ("all", ranks)]:
        print(f"{group} top1={sum(rank == 1 for rank in result)}/{len(result)} "
              f"top3={sum(rank <= 3 for rank in result)}/{len(result)} "
              f"MRR={statistics.mean(1/rank for rank in result):.3f}")
    print(f"Bekko INT8 {dim}d: {len(rows)} messages; load={load_ms:.1f} ms; "
          f"index={index_ms:.1f} ms; warm query median={statistics.median(timings):.2f} ms; "
          f"peak RSS={peak_rss_mib():.1f} MiB (pre-load peak={rss_before_load:.1f} MiB); "
          f"vector DB={db_path.stat().st_size} bytes")


if __name__ == "__main__":
    if len(sys.argv) != 4 or sys.argv[2] not in ("64", "128"):
        sys.exit(f"usage: {sys.argv[0]} <model-dir> <64|128> <temporary-db>")
    probe(Path(sys.argv[1]), int(sys.argv[2]), Path(sys.argv[3]), json.load(sys.stdin))
