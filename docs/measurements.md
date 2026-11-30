# Speed measurements

puna's model recommendations include an **estimated generation speed** (tokens per second). The estimate is memory bandwidth divided by model file size, scaled by a CPU-efficiency factor, and it rests on a small table of nominal bandwidth figures (`hardware/bandwidth.go`). It is provisional: it has been checked on exactly one machine, and puna runs on the CPU only until cria gets GPU backends.

**You can help make it accurate** by measuring on your own hardware. Apple Silicon (M1 to M4, Pro, Max, Ultra), AMD and Intel desktops, ARM and x86 servers, and anything with many memory channels are especially valuable, because the current numbers for them are guesses.

## How to contribute a measurement

1. **Get a clean checkout of `main`** and build:

   ```sh
   git clone https://github.com/rivory/puna && cd puna
   go build -o puna ./cmd/puna
   ```

2. **Close heavy applications** (browsers, builds) and, on a laptop, plug in the charger and avoid low-power mode. Note anything unusual (thermal throttling, other load) in your report.

3. **Download one or more catalog models** and measure each. A small, a medium and a large model for your RAM size is ideal (see `./puna recommend -all` for what fits):

   ```sh
   ./puna pull llama-3.2-3b-instruct
   ./puna bench -m "$(./puna pull llama-3.2-3b-instruct)"
   ```

   `bench` does one warm-up run and then three measured runs of 128 tokens with greedy decoding (so runs are comparable), and prints a ready-to-paste table row. It skips runs where the model stops early. Use `-json` for a machine-readable line and `-runs`/`-tokens` to change the sample.

4. **Add your rows** to the table below and open a pull request (or paste the rows into an issue if you prefer). Keep one row per machine and model, and please include the output of `./puna hardware` in the PR description.

### What makes a measurement useful

- Use catalog models (`puna models`) so results are comparable; the file name in the row is the model.
- Report what `bench` printed without rounding or editing it. The estimate column is what `puna recommend` predicted for that machine, so a large gap in either direction is exactly the finding we are after.
- Say if the run was not on a clean `main` (the revision column shows `+dirty` in that case), if the machine was on battery, or if it was a virtual machine or container with limited cores or memory.
- Do not include personal data. Hardware model, chip, core count and RAM are all that is needed.

### How the data will be used

Measured speeds will replace the nominal bandwidth figures and the single efficiency factor with per-chip values, and will tell us how far the estimates are off (see the ratio below). Rows stay here as the record.

## Measurements

Columns: date, machine, chip, OS, physical cores, RAM, model (file size), measured tokens/s as median (min-max over 3 runs), estimated tokens/s from `puna recommend`, time to first token in ms, puna revision, cria version.

| Date | Machine | Chip | OS | Cores | RAM | Model | Measured tok/s | Est. tok/s | TTFT ms | puna | cria |
|---|---|---|---|---|---|---|---|---|---|---|---|
| 2026-11-30 | MacBookPro16,1 | Intel(R) Core(TM) i7-9750H CPU @ 2.60GHz | darwin 26.6.2/amd64 | 6 | 32 GB | Llama-3.2-1B-Instruct-Q4_K_M.gguf (0.8 GB) | 27.8 (26.1-29.4) | 22 | 160 | e911508+dirty | v0.1.0 |
| 2026-11-30 | MacBookPro16,1 | Intel(R) Core(TM) i7-9750H CPU @ 2.60GHz | darwin 26.6.2/amd64 | 6 | 32 GB | Llama-3.2-3B-Instruct-Q4_K_M.gguf (1.9 GB) | 11.2 (11.2-11.6) | 9 | 420 | e911508+dirty | v0.1.0 |
| 2026-11-30 | Mac17,9 | Apple M5 Pro | darwin 26.7.1/arm64 | 15 | 24 GB | Llama-3.2-1B-Instruct-Q4_K_M.gguf (0.8 GB) | 102.7 (98.9-105.7) | 62 | 76 | 8ebcaac | v0.3.0 |
| 2026-11-30 | Mac17,9 | Apple M5 Pro | darwin 26.7.1/arm64 | 15 | 24 GB | Llama-3.2-3B-Instruct-Q4_K_M.gguf (1.9 GB) | 40.7 (37.8-41.9) | 25 | 219 | 8ebcaac | v0.3.0 |
| 2026-11-30 | Mac17,9 | Apple M5 Pro | darwin 26.7.1/arm64 | 15 | 24 GB | Meta-Llama-3.1-8B-Instruct-Q4_K_M.gguf (4.6 GB) | 16.1 (12.0-16.5) | 10 | 575 | 8ebcaac | v0.3.0 |

So far the estimate is about 20-25% below the measurement on this one machine (22 vs 27.8 and 9 vs 11.2 tok/s), which is the safe direction for a recommendation. One machine says nothing about the others.
