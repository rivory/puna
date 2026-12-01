# puna CLI

A small command-line tool to try GGUF models with the [puna](../../README.md) library: interactive chat, one-shot completions, and a quick way to check speed and sampling settings. It is also the reference for how an application uses the library, so it only depends on puna's public API and the standard library.

The CLI is pre-alpha, like the library: commands and flags may change between minor versions.

## Contents

- [Install](#install)
- [Quick start](#quick-start)
- [Commands](#commands)
  - [`chat`](#chat)
  - [`run`](#run)
- [Flags](#flags)
- [Choosing a model](#choosing-a-model)
- [Sampling](#sampling)
- [Statistics](#statistics)
- [Using it in scripts](#using-it-in-scripts)
- [Exit codes](#exit-codes)
- [Troubleshooting](#troubleshooting)

## Install

puna is a Go program in this repository; there is nothing to install globally. Build the binary once from the repository root (the first build compiles llama.cpp through cria and takes several minutes; Go caches it afterwards):

```sh
go build -o puna ./cmd/puna
```

This creates `./puna`. Every example below uses that binary and is run **from the repository root**. (You can also run without building: replace `./puna` with `go run ./cmd/puna`.)

You also need a model file in `.gguf` format. To get two tiny ones for a first try:

```sh
scripts/fetch-test-models.sh --all
```

They are saved in `models/` (see [Choosing a model](#choosing-a-model)).

## Quick start

```sh
# 1. build the binary (once)
go build -o puna ./cmd/puna

# 2. download the test models (once)
scripts/fetch-test-models.sh --all

# 3. chat with it
./puna chat -m models/SmolLM2-135M-Instruct-Q4_K_M.gguf -system "Be brief." -stats

# 4. or complete a prompt once (-temp 0 = always the most likely answer)
./puna run -m models/SmolLM2-135M-Instruct-Q4_K_M.gguf -max 32 -temp 0 "The capital of France is"
```

Expected output of the last command (it is deterministic with `-temp 0`):

```
 Paris. Paris is a city known for its historical landmarks, art museums, fashion, gastronomy, and culture. It is the political and economic center of France,
```

> **About the test models.** `SmolLM2-135M` is tiny (135 million parameters) and is here to check that everything works, not to give good answers. At the default sampling it can wander or repeat itself; `-temp 0` or `-preset precise` keeps it sensible. For real use, load a larger model (see [Choosing a model](#choosing-a-model)).

Every example passes the model with `-m`. To avoid repeating it, set `PUNA_MODEL` instead and leave `-m` out:

```sh
export PUNA_MODEL=models/SmolLM2-135M-Instruct-Q4_K_M.gguf
./puna chat
```

## Commands

```
./puna chat -m MODEL [flags]             interactive chat with a model
./puna run  -m MODEL [flags] [prompt]    one-shot completion (stdin if no prompt)
./puna help                              show usage
```

`MODEL` is the path to a `.gguf` file (the examples below use the SmolLM2 file from the [quick start](#quick-start)). Run `./puna <command> -h` for the flag list of a command.

### `chat`

Starts an interactive conversation. The model's own chat template formats the messages, the transcript is kept between turns, and the KV cache is reused, so follow-up turns only process the new text (`-stats` shows the cached token count).

```
$ ./puna chat -m models/SmolLM2-135M-Instruct-Q4_K_M.gguf -system "Be brief." -stats
llama 256M Q4_K - Medium
commands: /clear /save FILE /load FILE /exit  (Ctrl-C stops a reply)
> Say hi in 3 words.
Ohayou Gozai!
[stop] prompt=24 (cached 0) completion=7 ttft=73ms 98.9 tok/s
> Again
Yes!
[stop] prompt=43 (cached 31) completion=2 ttft=45ms 0.4 tok/s
```

The banner, the `>` prompt and statistics go to **stderr**; only the model's reply goes to **stdout**.

| In-chat command | Effect |
|---|---|
| `/clear` | Start a new conversation (keeps the system prompt). |
| `/save FILE` | Write the transcript as JSON (`[{"role": "...", "content": "..."}]`). |
| `/load FILE` | Replace the transcript with a saved one; the KV cache is rebuilt on the next turn. |
| `/exit`, `/quit` | Leave (so does end-of-input, Ctrl-D). |

**Ctrl-C** stops the reply that is being generated and keeps the partial text in the transcript; it does not quit. Use `/exit` or Ctrl-D to leave.

`chat` needs a model with a chat template. If the model has none (such as `stories260K`), the reply is an error rather than a guessed format; pass one with `-template` (for example `-template chatml`).

### `run`

Streams a **raw completion** of a prompt: no chat template, no history, nothing kept after the command. The prompt comes from the arguments, or from stdin when there are none.

```sh
./puna run -m models/SmolLM2-135M-Instruct-Q4_K_M.gguf -max 48 -temp 0 "Once upon a time"
echo "def fibonacci(n):" | ./puna run -m models/SmolLM2-135M-Instruct-Q4_K_M.gguf -max 64 -preset precise
```

This is the right tool for base models and for plain text continuation. For instruction-tuned models, use `chat`.

### `hardware`, `models`, `recommend` and `pull`

These commands help you choose and download a model. They need no model file.

```sh
./puna hardware                     # chip, cores, memory, estimated memory bandwidth
./puna models                       # the curated catalog (add -tag coder, chat, tiny, small, medium, large, server)
./puna recommend                    # which catalog models suit this machine, best first
./puna recommend -ctx 16384 -tag coder -commercial
./puna recommend -all               # also show models that are too big or too slow
./puna pull qwen2.5-7b-instruct     # download into the puna cache and print the path
```

`recommend` ranks models by memory fit (weights plus KV cache for `-ctx`, against the usable memory) and an estimated speed (memory bandwidth divided by model size). Models estimated below `-min-tps` (default 5 tokens/s) are left out. The speeds are provisional estimates and the FIT column says whether a model is `comfortable`, `tight`, `too-big` or `too-slow`.

`pull` is resumable (run the same command again after an interruption), verifies the sha256 from the catalog and only publishes the file once it is complete. It prints the final path on stdout, so it composes with the other commands:

```sh
./puna chat -m "$(./puna pull llama-3.2-3b-instruct)" -stats
```

Flags: `-dir` (default: the puna model cache under your user cache directory), `-token` or `$HF_TOKEN` for gated models, and `-url URL -file NAME [-sha256 HASH]` to download something that is not in the catalog.

### `bench`

Measures generation speed on this machine and prints a table row you can share. It runs one warm-up and then three measured runs of 128 tokens with greedy decoding, and compares the result with what `recommend` predicted.

```sh
./puna bench -m models/SmolLM2-135M-Instruct-Q4_K_M.gguf
```

Flags: `-runs N`, `-tokens N`, `-json` (one JSON line instead of the Markdown row), plus the shared flags. Contributing results helps calibrate the speed estimates: see [`docs/measurements.md`](../../docs/measurements.md).

## Flags

Shared by both commands:

| Flag | Default | Meaning |
|---|---|---|
| `-m PATH` | `$PUNA_MODEL` | Path to a `.gguf` file. Required one way or the other. |
| `-max N` | `0` | Maximum tokens to generate; `0` means until the model stops (or the context is full). |
| `-preset NAME` | `balanced` | Sampling preset: `precise`, `balanced`, `creative`. |
| `-temp T` | preset | Temperature override; `0` selects greedy decoding. |
| `-seed N` | random | Seed for reproducible output. |
| `-threads N` | library default | CPU threads for generation (`chat`, `run` and `bench`). |
| `-stop TEXT` | none | Stop generation when this text appears; the text is not printed. Repeat the flag for several. |
| `-reasoning` | off | Split `<think>...</think>` text from the answer: the answer goes to stdout, the thinking to stderr. |
| `-stats` | off | Print a statistics line to stderr after each reply. |
| `-v` | off | Show llama.cpp's own log output on stderr (loading details, warnings). |
| `-schema FILE` | none | Constrain the output to a JSON Schema read from a file (see [structured output](../../README.md#structured-output)). |
| `-grammar FILE` | none | Constrain the output with a GBNF grammar file. |
| `-force-json` | off | Constrain the output to valid JSON. Use only one of `-schema`, `-grammar` and `-force-json`. |

Only for `chat`:

| Flag | Default | Meaning |
|---|---|---|
| `-system TEXT` | none | System prompt. Nothing is injected when empty. |
| `-template NAME` | model's own | Chat template: a built-in name such as `chatml`, or a Jinja template string. |
| `-ctx N` | min(model context, 4096) | Context window in tokens. |
| `-drop-oldest` | off | When the window is full, drop the oldest messages (keeping the system prompt) instead of failing with `context window is full`. |

## Choosing a model

puna loads local GGUF files only. Where you get them is up to you:

- **Test models** (for checking that things work; do not judge answer quality by them): `scripts/fetch-test-models.sh --all` downloads `stories260K-f32.gguf` (1.2 MB, no chat template, only good for smoke tests, use it with `run`) and `SmolLM2-135M-Instruct-Q4_K_M.gguf` (105 MB, ChatML, fast but small).
- **Real models:** any llama.cpp-compatible GGUF, for example from Hugging Face. As a rule of thumb, a Q4_K_M file needs about its own size in RAM plus room for the KV cache; a 7B model is roughly 4 to 5 GB. A helper that recommends a model for your hardware, and a downloader, are on the [roadmap](../../README.md#roadmap).

Quantized models are faster and smaller; instruction-tuned ("instruct", "chat") models work with `chat`, base models are best with `run`.

## Sampling

| Preset | Temperature | Top-K | Top-P | Min-P | Use for |
|---|---|---|---|---|---|
| `precise` | 0.2 | 20 | 0.9 | 0.05 | extraction, code, factual answers |
| `balanced` | 0.7 | 40 | 0.95 | 0.05 | general chat (default) |
| `creative` | 1.0 | 100 | 1.0 | 0.02 | stories, brainstorming |

`-temp` overrides the preset's temperature (`-temp 0` is greedy and fully deterministic). `-seed N` makes sampled output reproducible for the same model, prompt and settings.

## Statistics

`-stats` prints one line to stderr per reply:

```
[stop] prompt=43 (cached 31) completion=2 ttft=45ms 0.4 tok/s
```

| Field | Meaning |
|---|---|
| `[stop]` / `[length]` / `[cancelled]` | Why generation ended: the model finished, `-max` or the context limit was reached, or you pressed Ctrl-C. |
| `prompt=N` | Tokens in the prompt, including the history. |
| `cached M` | Prompt tokens reused from the KV cache (no recomputation). |
| `completion=N` | Tokens generated. |
| `ttft` | Time to first token: prompt processing plus the first sample. |
| `tok/s` | Generation speed after the first token. It is `0.0` for replies shorter than two tokens and noisy for very short ones. |

## Using it in scripts

Replies go to stdout and everything else to stderr, so the output can be piped or captured:

```sh
# summarize something piped in
summary=$(git diff | ./puna run -m models/SmolLM2-135M-Instruct-Q4_K_M.gguf -preset precise -max 200 -seed 1 2>/dev/null)

# one question per line in, answers out
./puna chat -m models/SmolLM2-135M-Instruct-Q4_K_M.gguf < questions.txt 2>/dev/null > answers.txt
```

For fully deterministic output, combine `-seed` (or `-temp 0`) with the same model file and settings. Each line of stdin is one turn in `chat`; with piped input the session ends at end-of-input.

## Exit codes

| Code | Meaning |
|---|---|
| `0` | Success (including `-h`). |
| `1` | Runtime error: model not found or invalid, no model given, unknown preset, generation failed. |
| `2` | Usage error: missing or unknown command. |

In `chat`, a failed turn (for example a full context window) prints `error: ...` and the session continues.

## Troubleshooting

- **`no model: pass -m model.gguf or set PUNA_MODEL`**: you forgot `-m`; add `-m models/SmolLM2-135M-Instruct-Q4_K_M.gguf` (or your own model path).
- **`no chat template for this model`**: the model is a base model or lacks a template. Use `./puna run`, or pass `-template`.
- **`context window is full`**: raise `-ctx`, use `-drop-oldest`, or start over with `/clear`.
- **Odd, rambling or repetitive output**: small models do that, especially with random sampling. Try `-temp 0` or `-preset precise`, and use a larger model for anything beyond a smoke test.
- **Slow generation**: puna runs on the CPU only for now. Use a smaller or more heavily quantized model, or set `-threads` to your physical core count.
- **Noisy stderr or load failures**: add `-v` to see llama.cpp's log output.
