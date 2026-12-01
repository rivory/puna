<div align="center">

<img src="assets/puna-logo.png" width="160" alt="puna">

# puna

**An opinionated, higher-level Go library for running a local LLM in-process, built on [cria](https://github.com/rivory/cria).**

Load a `.gguf`, open a chat, range over the reply.

[![CI](https://github.com/rivory/puna/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/rivory/puna/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/go-1.24%2B-00ADD8?logo=go&logoColor=white)
[![License: MIT](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)
![Platforms](https://img.shields.io/badge/platforms-macOS%20%7C%20Linux-lightgrey)
![Status](https://img.shields.io/badge/status-pre--alpha-orange)

</div>

---

## What it is

puna is the layer above [cria](https://github.com/rivory/cria) (low-level Go bindings for llama.cpp). cria only mirrors `llama.h`; puna adds the decisions an application needs: chat templates, streaming, context-window management, sampling presets and usage reporting. It is aimed at **app developers embedding a local model in their own process**, not at serving models over HTTP.

- **Streaming as a Go iterator.** `Chat.Send` returns an `iter.Seq2[Chunk, error]`; `puna.Collect` gathers a whole reply. Chunks are always valid UTF-8.
- **Chat sessions.** A `Chat` keeps the transcript and reuses the KV cache between turns (longest common prefix), so follow-ups don't re-process the history.
- **Explicit, safe defaults.** Zero-value config structs give model-aware defaults. A full context window returns `ErrContextFull` unless you opt into dropping the oldest messages. An unknown chat template is an error, never a silent ChatML fallback.
- **Observable.** Silent by default; llama.cpp logs are routed to your `log/slog` logger. Every reply reports `Usage` (prompt, cached and completion tokens, time to first token, tokens per second).
- **No lock-in.** `Model.Cria()` hands you the underlying cria model when you need something puna doesn't wrap (unstable by design).

## Install

```sh
go get github.com/rivory/puna
```

| | |
|---|---|
| **Go** | 1.24+ |
| **Toolchain** | CGO enabled, a C11 / C++17 compiler (llama.cpp is compiled through cria) |
| **Platforms** | macOS (Intel, Apple Silicon), Linux x86_64, CPU only for now |
| **Dependencies** | the Go standard library and cria |

The first build compiles all of llama.cpp and takes several minutes; Go caches the result.

## Usage

The API is pre-alpha and **will change between minor versions**. A model plus a chat is the whole loop (errors elided for brevity; the compiled version lives in [`example_test.go`](example_test.go)):

```go
model, _ := puna.Load("models/SmolLM2-135M-Instruct-Q4_K_M.gguf", puna.ModelConfig{})
defer model.Close()

chat, _ := model.NewChat(puna.ChatConfig{System: "Be brief."})
defer chat.Close()

for chunk, err := range chat.Send(ctx, "Name a prime number.") {
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(chunk.Text)
}

// Or collect the whole reply at once.
text, last, _ := puna.Collect(chat.Send(ctx, "And another one?"))
fmt.Println(text, last.Usage.TokensPerSecond())
```

For one-shot work without history, `model.Generate(ctx, prompt, opts)` streams a raw completion and keeps no state.

A `Model` is shared and safe for concurrent use; create one `Chat` per conversation. A `Chat` owns a native context and returns `ErrBusy` if used from two goroutines at once. Close chats before (or let `Model.Close` close them for) the model they came from. Breaking out of the `for` loop or cancelling the context stops generation and keeps the partial reply in the transcript.

### Structured output

Constrain the model so its reply can only be valid text for a grammar. Give a JSON Schema, a GBNF grammar, or the generic JSON grammar:

```go
schema := `{"type":"object","properties":{"name":{"type":"string"},"age":{"type":"integer"}},"required":["name","age"]}`

text, _, err := puna.Collect(model.Generate(ctx, "A person as JSON: ",
	puna.Options{MaxTokens: 200, JSONSchema: schema}))
// {"name": "John", "age": 30}
```

`Options.JSONSchema`, `Options.Grammar` (with optional `GrammarRoot`) work with `Generate`, `Chat` and `Pool`; set only one of them. `grammar.FromJSONSchema` is also available on its own, and `grammar.JSON` accepts any JSON.

- **Supported schema features:** `type` (also lists), `enum`, `const`, `properties` and `required` (output keeps the schema's property order), `items`, `minItems`/`maxItems`, `minLength`/`maxLength`, `anyOf`/`oneOf`, local `$ref` into `$defs` (recursive too), `additionalProperties`.
- **Refused with `grammar.ErrUnsupported`:** `allOf`, `not`, `if`/`then`/`else`, `pattern`, `patternProperties` and external `$ref`, rather than silently producing output that breaks your schema.
- **Accepted but not enforced:** `minimum`/`maximum`, `multipleOf`, `format`, `uniqueItems`. Validate the result if these matter.
- **Set `MaxTokens` high enough** for the whole value: a reply cut by `MaxTokens` (`FinishLength`) can be incomplete JSON. Output is compact (at most one space between tokens).
- Small models still produce *plausible* values, not correct ones: the grammar guarantees the shape, not the content.

### Serving many requests: `Pool`

A `Chat` is one conversation. For a backend that answers many independent requests, use a `Pool`: a fixed number of workers on one shared model, with a FIFO queue in front.

```go
pool, _ := model.NewPool(puna.PoolConfig{Size: 2, QueueSize: 16})
defer pool.Close()

// stateless: send the whole conversation each time
for chunk, err := range pool.Chat(r.Context(), msgs) { ... }
// or a raw completion
text, _, err := puna.Collect(pool.Generate(r.Context(), prompt))
```

- **Bounded memory and CPU:** each worker owns a native context and KV cache, so `Size` is your concurrency limit. Threads are split across workers by default.
- **Backpressure:** when all workers are busy, requests wait in a FIFO queue (`QueueSize`, default `2*Size`); beyond that they fail fast with `ErrQueueFull`, which maps naturally to HTTP 503. A request's context cancels both its wait and its generation.
- **Cheap shared prefixes:** an idle worker is chosen by longest shared prompt prefix, so a repeated system prompt reuses the KV cache. `Usage.Queued` reports the wait time.
- `pool.Stats()` returns workers, busy and waiting counts. `pool.Close()` rejects queued requests with `ErrClosed` and waits for the ones in flight.

### Choosing and downloading a model

Three small, standard-library-only packages help an application pick and fetch a model; none of them is imported by the core, so scripts that only call `Generate` do not pay for them.

| Package | What it does |
|---|---|
| `puna/hardware` | `hardware.Detect()` reports chip, cores, memory (and how much is usable) and an estimate of memory bandwidth. |
| `puna/catalog` | A curated, embedded JSON list of models with checked sizes, sha256 sums and licenses (`catalog.Default()`, or `catalog.Load` for your own list), and `Recommend(hw, constraints)` which ranks them for a machine. |
| `puna/fetch` | `fetch.Download` saves a file with resume, sha256 verification, progress callbacks and atomic rename; `fetch.CacheDir()` is the default location. |

```go
hw, _ := hardware.Detect()
recs := catalog.Default().Recommend(hw, catalog.Constraints{Tag: "chat", CommercialOnly: true})
best := recs[0].Entry
path, err := fetch.Download(ctx, best.URL, cacheDir, best.File, fetch.Options{
	SHA256:   best.SHA256,
	Progress: func(done, total int64) { /* update your UI */ },
})
```

Recommendations weigh memory (weights plus KV cache for your context size plus overhead against the usable memory) and estimated speed. Token generation is limited by memory bandwidth, so speed is estimated as bandwidth divided by model size. **These speed numbers are provisional**: the bandwidth table is nominal vendor data and the CPU path is assumed to reach half of it. They have been checked on one machine only: a 2019 MacBook Pro 16" (Intel Core i7-9750H, 6 cores, 32 GB RAM, macOS, CPU backend). There, Llama 3.2 1B Q4_K_M was estimated at 22 tok/s and measured 27.8, and Llama 3.2 3B Q4_K_M was estimated at 9 and measured 11.2. puna runs on the CPU only for now; Apple Silicon will get much faster once cria has a Metal backend.

**Help us calibrate it:** if you can run `puna bench` on your hardware (Apple Silicon, AMD, ARM, servers and anything with a lot of memory bandwidth are the most valuable), please share the result. [`docs/measurements.md`](docs/measurements.md) explains how, and holds the table of results.

The CLI exposes the same flow: `puna hardware`, `puna models`, `puna recommend`, `puna pull` (see [`cmd/puna/README.md`](cmd/puna/README.md)).

### CLI

`cmd/puna` is a small tool to try a model without writing code:

```sh
go build -o puna ./cmd/puna
./puna chat -m models/SmolLM2-135M-Instruct-Q4_K_M.gguf -system "Be brief." -stats
./puna run  -m models/SmolLM2-135M-Instruct-Q4_K_M.gguf -max 32 -temp 0 "The capital of France is"
```

The test models are tiny and meant for checking the plumbing, not the quality of answers; see [`cmd/puna/README.md`](cmd/puna/README.md) for every command and flag.

### Configuration

Zero values select defaults.

| `ChatConfig` field | Meaning |
|---|---|
| `System` | System prompt. Nothing is injected when empty. |
| `ContextSize` | Tokens; `0` = min(model training context, 4096). |
| `Window` | `WindowError` (default, `ErrContextFull`) or `WindowDropOldest` (keeps the system prompt). |
| `Template` / `TemplateFunc` | Override the model's chat template with a name or Jinja string, or with a Go function. |
| `Options` | Default per-call `Options`: `MaxTokens`, `Sampling`, `Seed`. |

Sampling presets: `puna.Precise`, `puna.Balanced`, `puna.Creative` and `puna.Greedy` (always the most likely token, deterministic; note that a zero `Sampling` means "use the default", so `Sampling{Temperature: 0}` is not greedy), or set `Temperature`, `TopK`, `TopP` and `MinP` directly. With no sampling set, puna uses the model's own recommendation when its GGUF metadata has one (`general.sampling.temp`, `top_k`, `top_p`, `min_p`), else `Balanced`. Set `Options.Seed` for deterministic runs.

More per-call options (`puna.Options`):

| Field | Meaning |
|---|---|
| `Stop` | Strings that end generation. The stop text and anything after it are not returned (`FinishStop`); text that might be the start of a stop string is held back until it is clear, so a stop string is never partly emitted. |
| `Reasoning` | Split `<think>...</think>` text into `Chunk.Reasoning`; `Chunk.Text` then holds only the answer, and reasoning is not kept in the transcript. Off by default (text is returned unchanged). The model must write the opening `<think>` tag itself. |
| `Threads` | CPU threads for this call; `0` keeps the `Chat`/`Pool` setting. |
| `MaxTokens`, `Seed` | As above. |

Transcripts can be saved and restored with `Chat.SaveTranscript` and `Chat.LoadTranscript` (JSON).

## Roadmap

### v0.1: generation and chat (in progress)

- [x] `Load` for local `.gguf` files, `Model.Cria()` escape hatch
- [x] Stateless `Model.Generate` and a shared engine behind it and `Chat`
- [x] `Pool` for concurrent stateless requests (bounded workers, queue, prefix-aware)
- [x] Streaming chat as `iter.Seq2`, `Collect`, `Usage`
- [x] Chat templates from the model, with explicit overrides
- [x] KV cache reuse within a session, transcript save/load
- [x] Context-window policies (`ErrContextFull` / drop oldest)
- [x] Sampling presets, seeded runs, `ErrBusy` on concurrent use
- [x] Defaults from GGUF `general.sampling.*` metadata
- [x] Stop sequences, opt-in `<think>` reasoning chunks, per-call `Threads`
- [x] Structured output: raw GBNF and JSON Schema (`Options.Grammar` / `Options.JSONSchema`, package `grammar`)
- [x] Mid-decode cancellation (cria abort callback)
- [x] `cmd/puna` demo CLI (`chat`, `run`)
- [x] Model selection: `hardware` detection, curated `catalog`, `Recommend`, resumable `fetch` and the `hardware` / `models` / `recommend` / `pull` CLI commands
- [ ] GPU-aware recommendations (needs a cria GPU backend) and measured speed data per chip ([contribute measurements](docs/measurements.md))
- [x] CI (Linux, macOS Intel, macOS Apple Silicon) and a weekly catalog drift check

### Later

- **v0.2:** embeddings, typed `GenerateJSON[T]` from Go structs
- **v0.3:** tool calling
- KV state persistence (cria M12), cross-session prefix sharing, built-in templates for popular families, an OpenAI-compatible server in a sub-package

### Not planned

Training, remote inference, and anything that needs more than the cria surface.

## Testing

Tests need small GGUF models in `./models` (gitignored, never committed; downloads are checked against pinned sha256 sums). Set `PUNA_MODELS` to use another folder. Tests are skipped when a model is missing.

```sh
scripts/fetch-test-models.sh --all    # stories260K (1.2 MB) + SmolLM2 (105 MB)
go test ./...
```

- `stories260K-f32.gguf` (1.2 MB, no chat template): checks that a missing template is an error.
- `SmolLM2-135M-Instruct-Q4_K_M.gguf` (105 MB, ChatML): streaming, KV prefix reuse, cancellation and the context-full policy.

For local development against an unreleased cria, create an uncommitted `go.work` containing `use (. ../cria)`.

## CI

[`.github/workflows/ci.yml`](.github/workflows/ci.yml) runs on pushes to `main`, on pull requests and on manual dispatch. A `hygiene` job checks `gofmt` and that `go.mod`/`go.sum` are tidy. The `test` job fetches the test models, runs `go vet` and `go test` (with `PUNA_REQUIRE_MODELS` set, so a missing model fails instead of skipping), adds the race detector on Linux and prints the detected hardware. Pull requests run on Linux only unless they carry the `full-ci` label; `main` and manual runs use the full matrix: Linux x86_64, macOS Intel and macOS Apple Silicon. The compiled llama.cpp objects (the slow part of a cold build) and the test models are cached.

[`.github/workflows/catalog-check.yml`](.github/workflows/catalog-check.yml) verifies weekly (and when the catalog changes) that every model in `catalog/catalog.json` still exists on Hugging Face with the recorded size and sha256, using `go run ./internal/tools/catalogcheck`.

## License

puna is released under the [MIT License](LICENSE).

## Acknowledgements

Built on [cria](https://github.com/rivory/cria) and [llama.cpp](https://github.com/ggml-org/llama.cpp) by Georgi Gerganov and contributors (MIT).
