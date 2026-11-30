#!/usr/bin/env bash
# Download the GGUF models used by the tests into ./models (gitignored) and verify their sha256.
#
#   scripts/fetch-test-models.sh        # the tiny model used by the unit tests (1.2 MB)
#   scripts/fetch-test-models.sh --all  # plus the quantized model used by the integration tests (105 MB)
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p models

sha256() { shasum -a 256 "$1" | cut -d' ' -f1; }

fetch() { # name url sha256
  local file="models/$1"
  if [ -s "$file" ] && [ "$(sha256 "$file")" = "$3" ]; then return 0; fi
  echo "downloading $1"
  curl -fsSL --retry 3 -o "$file.tmp" "$2"
  if [ "$(sha256 "$file.tmp")" != "$3" ]; then
    rm -f "$file.tmp"
    echo "checksum mismatch for $1" >&2
    exit 1
  fi
  mv "$file.tmp" "$file"
}

# 1.2 MB Llama-architecture test model published by the llama.cpp maintainers.
fetch stories260K-f32.gguf \
  https://huggingface.co/ggml-org/test-model-stories260K/resolve/main/stories260K-f32.gguf \
  270cba1bd5109f42d03350f60406024560464db173c0e387d91f0426d3bd256d

if [ "${1:-}" = "--all" ]; then
  # SmolLM2-135M-Instruct, Q4_K_M (Apache-2.0): quantized weights, BPE tokenizer, chat template.
  fetch SmolLM2-135M-Instruct-Q4_K_M.gguf \
    https://huggingface.co/bartowski/SmolLM2-135M-Instruct-GGUF/resolve/main/SmolLM2-135M-Instruct-Q4_K_M.gguf \
    2e8040ceae7815abe0dcb3540b9995eaa1fa0d2ca9e797d0a635ae4433c68c2d
fi
