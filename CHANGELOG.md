# Changelog

Notable changes to Joypad. Versions follow [semantic versioning](https://semver.org).

## Unreleased

The first public version.

- Finds the models already on your computer (GGUF files, Hugging Face folders, LM Studio and
  Ollama) and shows them as a shelf of cartridges.
- Chat, with tools that let a model read, search and change files in a folder and run
  commands, each with your approval.
- Web search and page reading, through DuckDuckGo or your own SearXNG server.
- Quantize and convert, side-by-side compare, benchmarks with perplexity, and auto-tune.
- Hugging Face search and resumable downloads, and this week's trending models to test.
- Fine-tuning on your own data with LoRA, on the GPU in 4 bits or on the CPU.
- Saved chats, GPU / CPU / both switch, and a local OpenAI- and Anthropic-style API with
  a VS Code extension.
- Installers: a Windows setup program, a Homebrew cask, `.deb`, `.rpm` and Arch packages, and
  an install script, all built by the release workflow.
- The first start downloads a ready-made llama.cpp engine for the computer (CUDA, Metal or
  CPU), checked against pinned checksums; `joypad setup` switches between them. Converting
  and fine-tuning set up their Python tools when first used.
- Runs on Linux, macOS (Apple silicon) and Windows. `joypad --version` for bug reports.
