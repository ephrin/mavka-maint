#!/bin/sh
# Explicit online preparation only; the installed launcher never calls this.
set -eu
project_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
mkdir -p "$project_dir/.runtime/qwen"
cp "$project_dir/config/qwen/package.json" "$project_dir/.runtime/qwen/package.json"
cp "$project_dir/config/qwen/package-lock.json" "$project_dir/.runtime/qwen/package-lock.json"
npm ci --prefix "$project_dir/.runtime/qwen" --ignore-scripts --no-audit --no-fund
printf 'Qwen Code cached. Run make install. Existing llama.cpp and model are reused.\n'
