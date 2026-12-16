#!/usr/bin/env bash
set -euo pipefail

if [ -n "${GITFILE_INSTALL_DIR:-}" ]; then
  targets=("$GITFILE_INSTALL_DIR/gitfile")
else
  targets=("/usr/local/bin/gitfile" "$HOME/.local/bin/gitfile")
fi

removed=0
for target in "${targets[@]}"; do
  if [ -e "$target" ] || [ -L "$target" ]; then
    rm -f "$target"
    echo "removed $target"
    removed=1
  fi
done

if [ "$removed" -eq 0 ]; then
  echo "gitfile: not installed" >&2
  exit 1
fi
