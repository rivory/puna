# Changelog

All notable changes to puna. The project is pre-1.0: minor versions may break the API.

## Unreleased (heading to v0.1.0)

### Added
- Local model loading (`Load`), with `Model.Cria()` as an escape hatch to the underlying cria model.
- Streaming generation as `iter.Seq2[Chunk, error]`: stateless `Model.Generate`, conversational `Chat` (KV cache reuse, transcript save/load, context-window policies) and `Pool` for concurrent stateless requests (bounded workers, FIFO queue, prefix-aware worker choice).
- Chat templates from the model with explicit overrides; an unknown template is an error.
- Sampling presets, seeded runs, defaults from GGUF `general.sampling.*` metadata.
- Structured output: `Options.Grammar` (GBNF) and `Options.JSONSchema`, package `grammar` (`FromJSONSchema`, `JSON`).
- Stop sequences, opt-in `<think>` reasoning chunks, per-call `Threads`, mid-decode cancellation.
- `hardware` (detection and a provisional bandwidth estimate), `catalog` (curated models and `Recommend`), `fetch` (resumable, sha256-verified downloads).
- `cmd/puna` CLI: `chat`, `run`, `hardware`, `models`, `recommend`, `pull`, `bench`.
- CI on Linux, macOS Intel and macOS Apple Silicon, and a weekly catalog drift check.

### Known limitations
- CPU only until cria has GPU backends; speed estimates are provisional (see `docs/measurements.md`).
- Embeddings, a typed `GenerateJSON[T]` and tool calling are planned for later versions.
