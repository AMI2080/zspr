#!/bin/sh
# Downloads zspr, checks its SHA-256 checksum, and installs it on macOS or Linux.
#
#   curl -fsSL https://raw.githubusercontent.com/AMI2080/zspr/main/install.sh | sh
#
# To install another release, end the command with: sh -s -- v0.1.0
#
# ZSPR_INSTALL_DIR changes the folder, which is /usr/local/bin. The script uses
# sudo only if your account cannot write to the folder.
# ZSPR_RELEASES_URL replaces the releases page in tests.
set -u

fail() {
  printf '\nError: %s\n' "$1" >&2
  exit 1
}

has() { command -v "$1" >/dev/null 2>&1; }

download() { # url file
  if has curl; then
    curl -fsSL -o "$2" "$1"
  elif has wget; then
    wget -q -O "$2" "$1"
  else
    fail "install curl or wget, then try again."
  fi || fail "could not download $1"
}

sha256() {
  if has sha256sum; then
    sha256sum <"$1"
  elif has shasum; then
    shasum -a 256 <"$1"
  else
    fail "sha256sum or shasum is needed to check the download."
  fi | cut -d ' ' -f 1
}

# A function, so that an incomplete download of this script does nothing.
main() {
  version="${1:-}"
  releases="${ZSPR_RELEASES_URL:-https://github.com/AMI2080/zspr/releases}"
  folder="${ZSPR_INSTALL_DIR:-/usr/local/bin}"
  target="$folder/zspr"

  case "$version" in
    "") from="$releases/latest/download" ;;
    *[!0-9A-Za-z.-]*) fail "invalid version: use a release name such as v0.1.0." ;;
    v[0-9]*) from="$releases/download/$version" ;;
    *) fail "invalid version: use a release name such as v0.1.0." ;;
  esac

  case "$(uname -s)" in
    Darwin) os=darwin ;;
    Linux) os=linux ;;
    *) fail "this script is for macOS and Linux only." ;;
  esac
  case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    arm64 | aarch64) arch=arm64 ;;
    *) fail "zspr does not support this processor: $(uname -m)" ;;
  esac
  # A terminal that runs in Rosetta reports an Intel processor.
  if [ "$os" = darwin ] && [ "$(sysctl -n sysctl.proc_translated 2>/dev/null)" = 1 ]; then
    arch=arm64
  fi

  temp="$(mktemp -d)" || fail "could not create a temporary folder."
  trap 'rm -rf "$temp"' EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM

  # The list also gives the version of the latest release.
  download "$from/checksums.txt" "$temp/checksums.txt"
  line="$(grep -E "^[0-9a-f]{64}  zspr_v[0-9][0-9A-Za-z.-]*_${os}_$arch\.tar\.gz\$" "$temp/checksums.txt")"
  # No line, or more than one.
  [ "$(printf '%s\n' "$line" | grep -c .)" = 1 ] ||
    fail "the release has no single checksum for ${os}_$arch. Nothing was installed."
  expected="${line%% *}"
  file="${line##* }"
  release="${file#zspr_}"
  release="${release%"_${os}_$arch.tar.gz"}"
  [ -z "$version" ] || [ "$version" = "$release" ] ||
    fail "the checksums are for $release, not $version. Nothing was installed."

  printf 'Downloading zspr %s for %s_%s...\n' "$release" "$os" "$arch"
  download "$releases/download/$release/$file" "$temp/zspr.tar.gz"
  [ "$(sha256 "$temp/zspr.tar.gz")" = "$expected" ] ||
    fail "the checksum of the download is wrong. The file is damaged or was changed. Nothing was installed."
  printf 'The checksum is correct.\n'
  tar -xzf "$temp/zspr.tar.gz" -C "$temp" zspr || fail "could not extract the download."

  as_admin=
  mkdir -p "$folder" 2>/dev/null
  if [ ! -w "$folder" ]; then
    has sudo || fail "your account cannot write to $folder. Run this as root, or set ZSPR_INSTALL_DIR."
    as_admin=sudo
    printf 'Installing to %s. Enter your computer password if asked. It does not appear while you type.\n' "$folder"
  fi
  # The last step replaces an older version at once, so a failure keeps it.
  { $as_admin mkdir -p "$folder" &&
    $as_admin cp "$temp/zspr" "$target.new" &&
    $as_admin chmod 755 "$target.new" &&
    $as_admin mv -f "$target.new" "$target"; } || fail "could not copy zspr to $folder."

  "$target" --version || fail "zspr was copied to $folder, but it did not run. See https://github.com/AMI2080/zspr/blob/main/docs/setup.md"
  printf 'Installed in %s\n' "$folder"

  found="$(command -v zspr || true)"
  if [ -z "$found" ]; then
    printf '\nWarning: %s is not in your PATH. Add it, then open a new terminal.\n' "$folder"
  elif [ "$found" != "$target" ]; then
    printf '\nWarning: your terminal can run another copy of zspr first. Delete it to use this one:\n  %s\n' "$found"
  fi
  printf '\nTo sign in, run:\n\n  zspr auth login\n\n'
}

main "$@"
