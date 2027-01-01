#!/bin/bash
# Installs zspr on macOS. Finder opens this file in Terminal on a double-click.
set -u

source="$(cd "$(dirname "$0")" && pwd)/zspr"
folder=/usr/local/bin # In PATH by default. The setup guide uses it too.
target="$folder/zspr"

fail() {
  printf '\nError: %s\n' "$1" >&2
  exit 1
}

[ "$(uname -s)" = Darwin ] || fail "this installer is for macOS only."
[ -f "$source" ] || fail "zspr is not next to this installer. Extract the whole download, then try again."

printf 'zspr is a command-line tool. This window only installs it.\n\n'
printf 'It will be copied to %s. macOS can ask for your computer password,\n' "$target"
printf 'which does not appear while you type.\n\n'
printf 'Install it? [Y/n] '
read -r answer || answer=n
case "$answer" in
  "" | [Yy] | [Yy][Ee][Ss]) ;;
  *)
    printf '\nNothing was changed.\n'
    exit 0
    ;;
esac

{ sudo mkdir -p "$folder" && sudo install -m 755 "$source" "$target"; } ||
  fail "zspr could not be copied to $folder."

# macOS can block the program, because it is not signed by an Apple developer.
if ! "$target" --version; then
  printf '\nzspr was copied, but macOS did not run it.\n\n'
  printf 'If macOS blocked it: open System Settings, then Privacy & Security, and\n'
  printf 'select Open Anyway for zspr. If not, check that you downloaded the file for\n'
  printf 'your processor.\n\n'
  printf 'Setup guide: https://github.com/AMI2080/zspr/blob/main/docs/setup.md\n'
  exit 1
fi

printf '\nzspr is installed. To use it, open a new Terminal window and run:\n\n'
printf '  zspr auth login\n\n'
printf 'Setup guide: https://github.com/AMI2080/zspr/blob/main/docs/setup.md\n'

# Another copy can come first in PATH, such as one from "go install".
found="$(command -v zspr || true)"
if [ -n "$found" ] && [ "$found" != "$target" ]; then
  printf '\nWarning: your terminal can run another copy of zspr first. Delete it to use this one:\n  %s\n' "$found"
fi
