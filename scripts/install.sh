#!/bin/sh
set -eu
project_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
install_dir=${MAVKA_BIN_DIR:-"$HOME/.local/bin"}
data_dir=${MAVKA_DATA_DIR:-"$HOME/.local/share/mavka-maint"}
binary="$install_dir/mavka-maint"
mkdir -p "$install_dir" "$data_dir"
chmod 700 "$data_dir"
if [ -e "$binary" ] || [ -L "$binary" ]; then
  if [ -L "$binary" ] || ! "$binary" --version 2>/dev/null | /usr/bin/grep -q '^mavka-maint '; then
    printf 'Refusing to overwrite an unrelated executable: %s\n' "$binary" >&2
    exit 1
  fi
fi
temporary=$(mktemp "$install_dir/.mavka-maint.XXXXXX")
trap 'rm -f "$temporary"' EXIT HUP INT TERM
cp "$project_dir/bin/mavka-maint" "$temporary"
chmod 755 "$temporary"
mv -f "$temporary" "$binary"
if [ -f "$project_dir/.runtime/qwen/node_modules/@qwen-code/qwen-code/cli.js" ]; then
  if [ ! -d "$data_dir/qwen" ]; then
    cp -R "$project_dir/.runtime/qwen" "$data_dir/qwen"
  fi
fi
"$binary" setup
case ":$PATH:" in
  *":$install_dir:"*) printf 'Installed on PATH: %s\n' "$binary" ;;
  *) printf 'Installed: %s\nAdd this directory to your shell PATH: %s\n' "$binary" "$install_dir" >&2; exit 1 ;;
esac
