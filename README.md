# Joypad

[![CI](https://github.com/Akshat030307/joypad/actions/workflows/ci.yml/badge.svg)](https://github.com/Akshat030307/joypad/actions/workflows/ci.yml)
[![MIT licence](https://img.shields.io/badge/licence-MIT-blue.svg)](LICENSE)

<img src="docs/screenshots/intro.gif" width="100%" alt="A 15 second tour: download Qwen3-1.7B, quantize it, benchmark the quants, fine-tune it, let it edit files and compare two models">

Run open language models on your own machine, from the terminal. Joypad finds the models
already on your disk, lets you chat with them or have them work on your files, and can
quantize, compare, benchmark, download and fine-tune them. It runs on
[llama.cpp](https://github.com/ggml-org/llama.cpp), with no account and no telemetry.

On a laptop with a 6 GB GPU, from the shelf to one model's download, quantization, benchmark and fine-tune:

<p>
  <img src="docs/screenshots/shelf.png" width="49.1%" alt="The home screen: your models stand on a shelf as game cartridges">
  <img src="docs/screenshots/weekly.png" width="49.1%" alt="Trending this week: models picked for you, with how well each would fit your GPU">
  <img src="docs/screenshots/download.png" width="49.1%" alt="Search Hugging Face for Qwen3-1.7B and download the original weights">
  <img src="docs/screenshots/quantize.png" width="49.1%" alt="Quantize Qwen3-1.7B to Q8_0, Q5_K_M, Q4_K_M and Q3_K_M at once">
  <img src="docs/screenshots/bench.png" width="98.6%" alt="Benchmark the four quants: reply speed rises from 28 to 167 tokens a second while perplexity rises from 14.55 to 19.20">
  <img src="docs/screenshots/finetune.png" width="64.1%" alt="Fine-tune on 80 examples: the loss falls from 11.43 to 0.46, and the new model answers that its name is Pip">
  <img src="docs/screenshots/tools.png" width="34.1%" alt="A model writes fizzbuzz.py, runs it and reports the output">
  <img src="docs/screenshots/compare.png" width="43.8%" alt="Two models answer the same prompt side by side">
  <img src="docs/screenshots/permission.png" width="54.4%" alt="Before it creates a file, the model shows the change and asks">
</p>

## Install

| System | How |
| --- | --- |
| **Windows** | Run `joypad_…_windows_amd64_setup.exe` from the [latest release](https://github.com/Akshat030307/joypad/releases/latest) |
| **macOS** (Apple silicon) | `brew install --cask akshat030307/tap/joypad` |
| **Linux** | `curl -fsSL https://raw.githubusercontent.com/Akshat030307/joypad/main/scripts/install.sh \| sh`, or the `.deb`, `.rpm` or Arch package from the release |

Then run `joypad`. The first time, it downloads the engine that suits your GPU or CPU.

## Use

| Key | Action |
| --- | --- |
| `ctrl+o` | choose a model |
| `ctrl+p` or `/` | all commands: `/quantize`, `/compare`, `/bench`, `/download`, `/finetune`, `/tune`, `/api` … |
| `shift+tab` | let the model read and edit files in this folder; it asks before every change |
| `ctrl+f` | web search |
| `ctrl+g` | GPU, CPU or both |
| `ctrl+r` | earlier chats |

Commands the model runs are not sandboxed: read each one before you approve it.

`joypad serve` makes your models available to other programs, such as OpenCode or the
VS Code extension, through an OpenAI- and Anthropic-compatible API on `127.0.0.1`.

**[The guide](docs/guide.md)** covers everything else: each feature, the settings, where
files are kept, and building from source.

## Licence

[MIT](LICENSE). See [CONTRIBUTING.md](CONTRIBUTING.md) to help, and [SECURITY.md](SECURITY.md)
to report a problem privately.
