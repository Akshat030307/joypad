# Security

Joypad runs language models on your computer and, when you allow it, lets them read and
change files, run commands and open web pages. This page describes what protects you and how
to report a problem.

## Reporting a vulnerability

Please do not open a public issue. Use **Report a vulnerability** on the repository's
*Security* tab (GitHub private vulnerability reporting). Include the version
(`joypad --version`), what you did, and what happened.

## What the app protects

**Files.** Tools are off until you turn them on with `shift+tab`.
- The file tools cannot leave the folder the app was started in, not even through a symlink.
- Every change is shown to you as a diff first, unless you choose to allow file changes
  until you quit.
- Hidden files such as `.bashrc` or `.git/hooks` always ask, because other programs run them.

**Commands.** Each command is shown to you before it runs, unless you allowed that exact
command for the session. Commands are **not sandboxed**: an approved command can do
anything you can. A command stops after 2 minutes, along with anything it left in the
background (on Windows, background programs a command started are stopped when you quit).

**The web.** Web search is off until you turn it on with `ctrl+f`.
- The model cannot open addresses on this computer or on private networks (including
  Tailscale's `100.64.0.0/10`). This is checked on the address actually connected to, so
  DNS tricks do not get around it.
- The model opens addresses from you, from search results and from pages it has read. An
  address it puts together itself needs your approval, because a page could have tricked
  it into sending your data that way.
- What it searches for, and the addresses it opens, leave your computer.

**Model servers and the local API.**
- The llama.cpp servers listen on `127.0.0.1` only, behind a random key, and stop when you quit.
- The local API (`/api` or `joypad serve`) listens on `127.0.0.1` only and requires the
  key in `~/.config/joypad/api-key`, which only your user can read.

**Your data.** Saved chats and the API key are files only your user can read. Nothing is
sent anywhere except what you ask for: downloads from Hugging Face, web searches when they
are on, and the installs described below. There is no telemetry.

**Downloads the app makes for itself.** Each version of Joypad carries the SHA-256 of
every file it may download, and refuses one that does not match:
- the llama.cpp engine and NVIDIA's CUDA libraries, from llama.cpp's GitHub releases;
- the part of the llama.cpp source the converter needs;
- uv, from its GitHub releases, when it is not installed.

The converter's Python packages come from llama.cpp's requirements file, and fine-tuning
installs fixed versions of PyTorch and the training libraries from PyPI and the PyTorch index.
Training never runs code shipped inside a model, and compiled kernels are not fetched from the
Hugging Face Hub. `scripts/install.sh` checks the release against its checksums too.

**Unsigned programs.** Releases are not code-signed yet, so Windows SmartScreen and macOS
warn about them; the Homebrew cask removes macOS's quarantine flag. The checksums of every
file are published with each release.

## Out of scope

- What a model says. Models can be wrong, and can be talked into things by what they read.
  The approvals above exist because of that.
- Commands you approved.
- Problems in llama.cpp, PyTorch or other projects. Please report those to them, but tell us
  too if Joypad uses them in an unsafe way.
