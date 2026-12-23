# Joypad

[![CI](https://github.com/Akshat030307/joypad/actions/workflows/ci.yml/badge.svg)](https://github.com/Akshat030307/joypad/actions/workflows/ci.yml)
[![MIT licence](https://img.shields.io/badge/licence-MIT-blue.svg)](LICENSE)

A terminal app for running open language models on your own machine. It finds the
models already on your disk, lets you chat with them or have them work on your files,
and can quantize, compare, benchmark, download and fine-tune them.
[llama.cpp](https://github.com/ggml-org/llama.cpp) does the inference.

Everything runs locally. There is no account and no telemetry; the only things that leave
your computer are the downloads and web searches you ask for.

![Joypad's home screen: the models on this computer stand on a shelf as game cartridges](docs/screenshots/shelf.png)

## Install

| System | How |
| --- | --- |
| **Windows** | Download `joypad_…_windows_amd64_setup.exe` (or `arm64`) from the [latest release](https://github.com/Akshat030307/joypad/releases/latest) and run it. No administrator rights needed |
| **macOS** (Apple silicon) | `brew install --cask akshat030307/tap/joypad` |
| **Linux** | `curl -fsSL https://raw.githubusercontent.com/Akshat030307/joypad/main/scripts/install.sh \| sh` |
| Debian, Ubuntu | the `.deb` from the latest release: `sudo apt install ./joypad_…_linux_amd64.deb` |
| Fedora, openSUSE | the `.rpm`: `sudo dnf install ./joypad_…_linux_amd64.rpm` |
| Arch | `yay -S joypad-bin`, or the `.pkg.tar.zst` with `sudo pacman -U` |

Then run `joypad`. The first time, it downloads the llama.cpp engine that suits your
computer, checked against the checksum this version was built with:

| Your computer | Engine | Download |
| --- | --- | --- |
| NVIDIA GPU, driver 580 or later | CUDA 13 | about 230 MB, plus 420 MB of NVIDIA's CUDA libraries if they are not installed |
| older NVIDIA GPU or driver (528 or later) | CUDA 12 | 250 to 390 MB, plus the libraries if needed |
| Mac with Apple silicon | Metal | 17 MB |
| anything else | processor only | about 25 MB |

`joypad setup --cpu` or `--gpu` switches to another one. Converting Hugging Face models
and fine-tuning set up their Python tools the first time they are used (uv and Python are
downloaded too, if missing).

Linux with an NVIDIA GPU is where Joypad is developed and tested most. macOS and Windows
are tested automatically on every change, but have had less use by hand; reports are welcome. Intel Macs have
no ready-made engine; build one from source as below.

### From source

Needs `go`. To build the engine yourself instead of downloading it, also `git`, `cmake`
and a C++ compiler (and the CUDA toolkit for NVIDIA GPUs).

```sh
git clone https://github.com/Akshat030307/joypad
cd joypad
go build -o ~/.local/bin/joypad .     # then `joypad` downloads the engine
scripts/setup.sh                      # or: build the engine from source (Linux)
```

`setup.sh` builds the llama.cpp release this version was tested with; `--update` builds the
newest instead, at your own risk.

## Landing page

Your models stand on a shelf as game cartridges, each with its own creature. A bigger
model gets a bigger creature, the cartridge colour shows the model family, and a stronger
quantization leaves fewer shades. Creatures sleep until you select or load their model.
Grey cartridges need converting first. Dashed outlines are this week's models to test,
and fill with colour as they download. The bar below shows how the selected model would
fill your GPU.

| Key | Action |
| --- | --- |
| `←` `→`, or the mouse wheel | browse |
| `tab`, `↑` `↓` | next or previous section |
| `enter`, or click the selected one | load, convert or download |
| `del` | delete |

The shelf needs a terminal of about 64x25 with 256 colours; smaller ones get a plain page.
Set *Landing page* in `/settings` to `still` for no motion, or `simple` for the plain page.

## Let a model work on your files

Start `joypad` in the folder you want it to work in, and press `shift+tab`:

![A model writes fizzbuzz.py, runs it and reports the output](docs/screenshots/tools.png)

| Mode | What the model may do |
| --- | --- |
| chat only | Talk |
| tools on, asks first | List, read and search files in the folder. Every change and command is shown to you first |
| tools on, file changes allowed | Also create and edit files without asking, until you quit |

When it asks, press `y` for yes, `n` for no, or `a` to stop being asked about file changes
(or about that exact command) until you quit.

![Before it creates a file, the model shows the change and asks](docs/screenshots/permission.png)

- File tools cannot leave the folder, not even through a symlink.
- Hidden files such as `.bashrc` or `.git/hooks` always ask.
- Commands are not sandboxed: an approved command can do anything you can. Read it first.
  It stops after 2 minutes, along with anything it left in the background.
- Small models make mistakes. Around 4B parameters and up is a sensible start, and a
  larger context in `/settings` helps with bigger files.

## Let a model use the web

Press `ctrl+f`, or use `/web`. The model can then search the web and read pages, with or without
the file tools. Searches go to DuckDuckGo, without an account. To use your own
[SearXNG](https://docs.searxng.org) server instead, enter its address under *Search server* in
`/settings`; the server must allow the `json` format.

DuckDuckGo's results come from its plain HTML page, which is not an official API: it can
change or limit automated searches at any time. For regular use, a SearXNG server (it runs
in one Docker container) is more reliable, and keeps your searches to yourself.

- The model decides when to search. If it does not, ask it to.
- What it searches for leaves your computer, and so do the addresses it opens.
- It opens addresses from you, from search results and from pages it read. When it puts an address
  together itself, it asks first, because a page could have tricked it into sending your
  data that way.
- It cannot open addresses on this computer or on your private network.
- Pages are read as text. Those that only work in a browser, and PDF files, do not.
- Check what matters. Small models often answer from the short search excerpts, which can
  be out of date; asking them to open the page helps.

## Compare two models

`/compare` sends one prompt to two models and shows the replies side by side, with each
one's speed, time to the first token and how much of it fit on the GPU. The replies run one
after the other, so the speeds are fair.

![Two models answer the same prompt side by side](docs/screenshots/compare.png)

## Models to test each week

```sh
scripts/weekly.sh           # every Monday at 10:00; also takes status and off
joypad weekly               # show the list
joypad weekly get 1 3       # download by number
```

The list holds the trending GGUF models on Hugging Face that your engine supports and your
hardware can run, with the file that suits it best. Copies of other models with their
safety training removed are left out; `/download` still finds them. Nothing is downloaded
until you choose it.

## GPU or CPU

Press `ctrl+g`, or use `/gpu`, to choose where models run. A loaded model moves right away.

| Mode | What happens |
| --- | --- |
| auto | As much of the model as fits goes on the GPU, the rest on the CPU. The default |
| GPU only | The whole model on the GPU, for full speed. If it does not fit, it is not loaded, and you see what is using the memory |
| CPU only | Slower, but leaves the GPU to your other programs |

Chat, compare and benchmarks all follow this choice. Benchmarks keep a GPU and a CPU result
for each model. The status bar shows how many layers are on the GPU. If that is not all of
them, try a smaller quant, a smaller context in `/settings`, or closing other programs that
use the GPU.

## Teach a model from your own data

`/finetune`, or without the app:

```sh
joypad finetune qwen3-1.7b --data examples.jsonl --passes 2
```

It trains a LoRA on your data, merges it into the model, and adds the result to your library
as a new model, such as `Qwen3-1.7B-examples Q8_0`. The original stays as it is. Use
`/compare` to see what changed.

The data can be

| Format | Each example |
| --- | --- |
| `.jsonl`, `.json`, `.csv`, `.parquet` | a conversation (`messages`), or a question and its answer (`prompt` and `completion`, `instruction` and `output`, `question` and `answer`) |
| the same, with a `text` column | a text to learn to write like |
| `.txt`, `.md` | one long text |
| a Hugging Face dataset | for example `tatsu-lab/alpaca`, or `name@split` |

- It learns the answers only, not the questions. About one example in twenty is kept aside,
  and the job reports how well the model predicts those before and after.
- The first time, it installs PyTorch and the training libraries into
  `~/.local/share/joypad/train`, about 7 GB.
- It trains on the GPU in 4 bits (QLoRA), or on the CPU in CPU only mode, which is much slower.
  A 1.7B model needs about 2 GB of GPU memory, a 4B model about 4 GB.
- Start from original weights when you can (`/download`, then *original weights*). It can start
  from a GGUF file, but those are already compressed, the result is compressed again, and it
  first unpacks the file, which takes about 2 GB of disk per billion parameters for the run.
- Merging needs about 2.5 GB of memory per billion parameters.
- Chat waits while it trains. The adapter and a record of each run are kept in
  `~/.local/share/joypad/finetunes`. Everything the training libraries print goes to
  `~/.cache/joypad/finetune/NAME.log`.
- What to expect: 80 short conversations, 2 passes on Qwen3-1.7B, train in about two minutes
  and reliably teach the model a new name. A habit like a fixed sign-off carries over to some new
  questions, not all of them. More varied examples generalise better than more passes.

## Faster settings for a model

`/tune` tries about ten engine settings on one model and keeps what makes it faster: how the
context memory is stored, how much it reads at a time, and how many processor threads it uses.
It takes a few minutes and other models have to wait. Settings only count if they are at
least 3% faster when measured twice. Each model is tuned separately for auto, GPU only and CPU only.

When a model only partly fits the GPU, it also measures smaller contexts. Open `/tune` on the
model again to see the results, choose one of those, or go back to the defaults.
Benchmarks always use the default settings, so that models stay comparable.

## Earlier chats

Chats are saved as you go. `ctrl+r` or `/chats` lists them, `enter` opens one and `del`
deletes it. `joypad -c` opens the app with the latest. They are kept on this computer only,
in files that other users cannot read. To stop saving, set *Save chats* to `off` in `/settings`.

## Use your models in other programs

Turn on `/api` in the app, or run `joypad serve` without the app. Then

```sh
joypad api              # the address, the key, and settings for OpenCode and others
```

The address is `http://127.0.0.1:4747/v1`. It speaks the OpenAI interface (`/chat/completions`,
`/completions`, `/responses`) and Anthropic's `/messages`. The model called `joypad` is
whichever one you chose in the app; any other model loads when a program asks for it by name.
A swap waits until the current reply is done. Only this computer can connect, and only with the key.

OpenCode needs a *Context* of at least 16384 in `/settings`, as its own instructions take about
9000 tokens. Models under about 4B parameters rarely manage its tools.

### VS Code

```sh
scripts/vscode.sh           # then reload VS Code
```

The Joypad icon in the side bar opens a chat that can include the code you selected. Right-click
a selection for *Edit Selection with Local Model*, which shows the change before applying it.

## Delete a model

```sh
joypad rm qwen3-4b q4_k_m
```

This shows the files and asks first. Deleting is permanent unless you add `--trash`. If several models
match, nothing is deleted. In the app, use `/delete`, or `del` on the shelf.

## Use

| Key | Action |
| --- | --- |
| `ctrl+o` | choose a model |
| `ctrl+p`, or `/` in an empty input | all commands |
| `enter` / `ctrl+j` | send / new line |
| `esc` | stop a reply, or go back |
| `pgup` / `pgdn` | scroll |
| `ctrl+t` | show or hide a model's thinking and full tool output |
| `shift+tab` | what the model may do in this folder |
| `ctrl+f` | web search on or off |
| `ctrl+r` | earlier chats |
| `ctrl+g` | run models on the GPU, the CPU or both |

| Command | What it does |
| --- | --- |
| `/models` | Every model found on disk, with an estimate of whether it fits your GPU |
| `/quantize` | Turns a Hugging Face folder or GGUF file into smaller GGUF files |
| `/compare` | Sends one prompt to two models, side by side |
| `/bench` | Speed, time to first token, memory, and optionally perplexity |
| `/weekly` | This week's models to test |
| `/delete` | Removes a model from disk |
| `/tools` | What the model may do in this folder |
| `/download` | Searches Hugging Face; interrupted downloads resume |
| `/jobs` | Progress and logs; jobs keep running while you do other things |
| `/chats` | Earlier chats |
| `/finetune` | Teaches a model from your own data |
| `/tune` | Finds the fastest settings for a model |
| `/web` | Lets the model search the web |
| `/api` | Lets editors and other programs use your models |
| `/gpu` | Runs models on the GPU, the CPU or both |
| `/settings` | Temperature, context size, thinking, landing page, search server, saving chats, system prompt |

`joypad list` prints the models without opening the app.

## Good to know

- **Which models can run.** GGUF language models run directly. Hugging Face folders
  need `/quantize` first. Other models (image, speech, ONNX) are listed with the
  reason they cannot run.
- **Base models** have no chat template, so they continue your text instead of
  answering it.
- **Compare** has no chat history, and generates the replies one after the other so the
  speeds are fair. If both models fit in VRAM they stay loaded; otherwise they swap.
- **Perplexity** uses the first 32 chunks of WikiText-2. Use it to compare quants of one
  model, not different models. The percentage is relative to the largest file measured.
- **Quantize from the original weights** when you can. Re-quantizing a quantized file
  works, but loses more quality.

## Files

These are the Linux and macOS places. On Windows, settings are in `%APPDATA%\joypad` and
everything else in `%LOCALAPPDATA%\joypad`.

| Path | Contents |
| --- | --- |
| `~/.config/joypad/config.json` | Settings. Add folders to `model_dirs` to search more places |
| `~/.local/share/joypad/models` | Models you download or create |
| `~/.local/share/joypad/engine` | The engine `joypad setup` downloaded |
| `~/.local/share/joypad/llama.cpp` | An engine built by `scripts/setup.sh`. Set `JOYPAD_LLAMA_CPP` to use another checkout |
| `~/.local/share/joypad/benchmarks.json` | Benchmark results |
| `~/.local/share/joypad/weekly.json` | This week's models to test |
| `~/.local/share/joypad/chats` | Your chats |
| `~/.local/share/joypad/tuned.json` | Results of `/tune` |
| `~/.local/share/joypad/train` | PyTorch and the training libraries for `/finetune` |
| `~/.local/share/joypad/finetunes` | The adapter and a record of each fine-tune |
| `~/.config/joypad/api-key` | The key for the local API. Delete it to get a new one |

The model server listens on `127.0.0.1` only, behind a random key, and stops when you quit.
The port of the local API is `api_port` in `config.json`.

## Contributing and security

See [CONTRIBUTING.md](CONTRIBUTING.md) to build, test and find your way around the code, and
[SECURITY.md](SECURITY.md) for what the app protects and how to report a problem privately.

## Licence

[MIT](LICENSE). llama.cpp, which Joypad downloads and builds, is MIT-licensed too. Models
come with their own licences; check them before you use or share a model, or a fine-tune of one.
