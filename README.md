# Joypad

[![CI](https://github.com/Akshat030307/joypad/actions/workflows/ci.yml/badge.svg)](https://github.com/Akshat030307/joypad/actions/workflows/ci.yml)
[![MIT licence](https://img.shields.io/badge/licence-MIT-blue.svg)](LICENSE)

<p>
  <img src="docs/screenshots/shelf.png" width="51.5%" alt="The home screen: your models stand on a shelf as game cartridges">
  <img src="docs/screenshots/tools.png" width="46.7%" alt="A model writes fizzbuzz.py, runs it and reports the output">
  <img src="docs/screenshots/compare.png" width="43.8%" alt="Two models answer the same prompt side by side">
  <img src="docs/screenshots/permission.png" width="54.4%" alt="Before it creates a file, the model shows the change and asks">
</p>

Run open language models on your own machine, from the terminal. Joypad finds the models
already on your disk, lets you chat with them or have them work on your files, and can
quantize, compare, benchmark, download and fine-tune them. It runs on
[llama.cpp](https://github.com/ggml-org/llama.cpp), with no account and no telemetry.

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
