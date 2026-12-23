# Contributing

Thanks for helping. Bug reports, fixes and new ideas are all welcome. For a bigger change,
open an issue first so we can agree on the approach before you spend time on it.

## Build and test

You need Go (the version in `go.mod`). To run models you also need the engine, which
`scripts/setup.sh` builds once.

```sh
go build -o joypad .
go test -race ./...
gofmt -l .          # should print nothing
go vet ./...
```

The tests need no models, GPU or network. CI also builds for macOS and Windows, so keep
code for one system in files with build tags (see `internal/proc`).

## Try your changes without touching your own setup

Point the app at empty folders, and at your existing engine:

```sh
export XDG_CONFIG_HOME=/tmp/pg/config XDG_DATA_HOME=/tmp/pg/data XDG_CACHE_HOME=/tmp/pg/cache
export JOYPAD_LLAMA_CPP=$HOME/.local/share/joypad/llama.cpp
./joypad
```

It still finds the models already on your disk, because it searches your home folder and the
usual system places. Settings, downloads, chats and fine-tunes go to the folders above.

## Where things are

| Package | What it does |
| --- | --- |
| `internal/tui` | The terminal interface (Bubble Tea): the shelf, chat, dialogs and every screen |
| `internal/engine` | Runs llama.cpp: model servers, converting, quantizing, benchmarks, auto-tune |
| `internal/models` | Finds model files on disk and works out what each one can do |
| `internal/agent` | The tools a model can use in a folder, and what needs your approval |
| `internal/web` | Web search and reading pages as text, with the private-network block |
| `internal/api` | The local OpenAI- and Anthropic-style API for other programs |
| `internal/train` | Fine-tuning; `train.py` is embedded and run in its own Python environment |
| `internal/hf` | Hugging Face search and downloads |
| `internal/weekly` | This week's models to test |
| `internal/history` | Saved chats |
| `internal/jobs` | Long tasks that run in the background |
| `internal/proc` | Child processes that stop when the app does |
| `internal/gguf`, `internal/config` | GGUF headers; settings and file locations |
| `vscode/` | The VS Code extension, plain JavaScript with no build step |

## Style

- Format with `gofmt`. Keep dependencies few.
- Text people read in the app is short, plain English: say what happens and what to do,
  without jargon where a plain word works. Errors say what went wrong and how to fix it.
- Anything that changes files, runs commands, opens addresses or listens on a port needs a
  test, and a line in `SECURITY.md` if it changes what is protected.
- Add a line to `CHANGELOG.md` under *Unreleased* for anything people will notice.

## Updating llama.cpp

The app downloads one tested llama.cpp release, pinned with the checksum of every file:

```sh
go run ./scripts/pins b13600 0.13.13     # llama.cpp release, uv version
```

This rewrites `internal/engine/pins.go`, `internal/fetch/uv_pins.go` and the two source files
the app reads its architecture lists from. Then test chat, quantize, benchmarks and a short
fine-tune with `joypad setup` before releasing.

## Releasing

1. Move the *Unreleased* part of `CHANGELOG.md` under the new version.
2. Tag and push: `git tag v0.2.0 && git push origin v0.2.0`.

The release workflow builds archives for every system, `.deb`, `.rpm` and Arch packages, and
the Windows installers, and publishes the Homebrew cask and the AUR package when these
repository secrets exist:

| Secret | For |
| --- | --- |
| `HOMEBREW_TAP_TOKEN` | a token that can push to `Akshat030307/homebrew-tap` |
| `AUR_KEY` | the private SSH key of the AUR account that owns `joypad-bin` |

To try the packaging without publishing: `goreleaser release --snapshot --clean`.

## Reporting bugs

Use the bug report form. `joypad --version` and the log in `/jobs` (or the model server's
log it points to) help most.

By contributing, you agree that your work is released under the [MIT licence](LICENSE).
