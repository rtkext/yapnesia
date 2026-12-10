# Bekko integration experiment implementation plan

**Spec:** [Bekko retrieval experiment](../specs/2026-12-09-bekko-retrieval-experiment.md)

- [x] Add pinned 64d/128d artifact verification and a test-only Python CPU ONNX harness; run with no downloaded Python source.
- [x] Add the same labeled bilingual fixtures to a Go opt-in sessionindex test; assert scoped message provenance, visibility, model output shape and a positive retrieval control. Report retrieval quality and performance for both exports.
- [x] Document setup and add `make test-bekko`; run the actual artifacts and then the standard Go race suite without experiment configuration.

On 34 synthetic messages and 12 labeled queries, 64d found 7 targets in the top 3 (MRR 0.503), and 128d found 9 (MRR 0.667). Both found 3 of 6 cross-language targets in the top 3. This compares the two exports on the fixture, not against production search.
