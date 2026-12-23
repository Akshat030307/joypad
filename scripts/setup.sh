#!/usr/bin/env bash
# Builds the llama.cpp engine, the converter environment and the app itself.
# Safe to run again: finished steps are quick. Pass --update for the newest engine
# instead of the version the app was tested with.
set -euo pipefail

repo=$(cd "$(dirname "$0")/.." && pwd)
data=${XDG_DATA_HOME:-$HOME/.local/share}/joypad
src=$data/llama.cpp
cpus=$(getconf _NPROCESSORS_ONLN 2>/dev/null || echo 2)
jobs=${JOBS:-$(( cpus / 2 > 0 ? cpus / 2 : 1 ))}

for t in git cmake go uv c++; do
  command -v "$t" >/dev/null || { echo "setup: $t is required" >&2; exit 1; }
done
mkdir -p "$data"

# The llama.cpp release this version of the app was tested with, as the app downloads it.
tested=$(grep -oE 'const Tag = "b[0-9]+"' "$repo/internal/engine/pins.go" | grep -oE 'b[0-9]+')
tag=
if [[ ${1:-} == --update ]]; then
  tag=$(git ls-remote --tags https://github.com/ggml-org/llama.cpp | grep -oE 'refs/tags/b[0-9]+$' | sed 's#refs/tags/##' | sort -V | tail -1)
elif [[ ! -d $src ]]; then
  tag=$tested
fi
if [[ -n $tag ]]; then
  echo "==> llama.cpp $tag"
  if [[ -d $src ]]; then
    git -C "$src" fetch -q --depth 1 origin tag "$tag"
    git -C "$src" -c advice.detachedHead=false checkout -q "$tag"
  else
    git -c advice.detachedHead=false clone -q --depth 1 -b "$tag" https://github.com/ggml-org/llama.cpp "$src"
  fi
fi

flags=(-DCMAKE_BUILD_TYPE=Release -DLLAMA_BUILD_TESTS=OFF -DLLAMA_BUILD_EXAMPLES=OFF)
if command -v nvcc >/dev/null; then
  echo "==> building the engine with CUDA (several minutes the first time)"
  flags+=(-DGGML_CUDA=ON -DCMAKE_CUDA_ARCHITECTURES=native)
else
  echo "==> building the engine for CPU only, because nvcc was not found"
fi
command -v ninja >/dev/null && flags+=(-G Ninja)
cmake -S "$src" -B "$src/build" "${flags[@]}" >/dev/null
nice -n 10 cmake --build "$src/build" -j "$jobs" --target llama-server llama-quantize llama-bench llama-perplexity

echo "==> converter environment"
[[ -d $data/venv ]] || uv venv -q --python 3.12 "$data/venv"
VIRTUAL_ENV=$data/venv uv pip install -q --index-strategy unsafe-best-match \
  -r "$src/requirements/requirements-convert_hf_to_gguf.txt"

echo "==> app"
mkdir -p "$HOME/.local/bin"
(cd "$repo" && go build -o "$HOME/.local/bin/joypad" .)
echo "Done. Run: joypad"
