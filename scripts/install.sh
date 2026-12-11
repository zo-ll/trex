#!/bin/sh
# Installs trex for this user, without administrator access. Linux only.
#
#   s=$(curl -q -fsSL https://raw.githubusercontent.com/zo-ll/trex/main/scripts/install.sh) && sh -c "$s" install.sh
#   sh install.sh --version 0.2.5 --dir "$HOME/bin"
#   sh install.sh --file ./trex     # a local build, as make install does
#   sh install.sh --no-skill        # do not tell your agents about trex
#   sh install.sh --uninstall
#
# The old binary stays until the new one has passed every check. Your Rex config
# and your saved sessions stay in each case.
set -eu

fail() { printf 'trex install: %s\n' "$1" >&2; exit 1; }

# In a function, so that a download of this script that breaks off runs nothing.
main() {
  base=${TREX_INSTALL_BASE_URL:-https://github.com/zo-ll/trex/releases}
  version='' dir='' file='' uninstall=0 skill=1
  while [ $# -gt 0 ]; do
    case $1 in
      --version) [ $# -ge 2 ] || fail "--version needs a value."; version=${2#v}; shift 2 ;;
      --dir) [ $# -ge 2 ] || fail "--dir needs a value."; dir=$2; shift 2 ;;
      --file) [ $# -ge 2 ] || fail "--file needs a value."; file=$2; shift 2 ;;
      --uninstall) uninstall=1; shift ;;
      --no-skill) skill=0; shift ;;
      *) fail "unknown option $1. Options: --version <v>, --dir <folder>, --file <binary>, --no-skill, --uninstall." ;;
    esac
  done
  [ -z "$version" ] || [ -z "$file" ] || fail "use --version or --file, not both."
  case $version in
    *[!0-9A-Za-z.-]*) fail "'$version' is not a version." ;;
    0.[01].* | 0.2.[0-3]) fail "this script installs version 0.2.4 and later." ;; # older ones have no -version
  esac
  if [ -z "$dir" ]; then
    [ -n "${HOME:-}" ] || fail "HOME is not set. Use --dir <folder>."
    dir=$HOME/.local/bin
  fi
  case $dir in /*) ;; *) dir=$PWD/$dir ;; esac
  [ ! -d "$dir/trex" ] || fail "$dir/trex is a folder."

  if [ "$uninstall" = 1 ]; then
    if [ ! -e "$dir/trex" ] && [ ! -L "$dir/trex" ]; then
      fail "there is no trex in $dir. Use --dir <folder> for another one."
    fi
    "$dir/trex" -skill remove 2>/dev/null || true # versions before 0.2.14 have no skill
    rm -f "$dir/trex" || fail "cannot remove $dir/trex."
    echo "Removed $dir/trex."
    case ${XDG_STATE_HOME:-} in /*) state=$XDG_STATE_HOME/trex ;; *) state=${HOME:-}/.local/state/trex ;; esac
    [ ! -d "$state" ] || echo "Your saved sessions stay in $state. Remove that folder to delete them."
    return
  fi

  [ "$(uname -s)" = Linux ] || fail "trex runs only on Linux."
  mkdir -p "$dir" || fail "cannot make $dir."
  # In the install folder, so that the last step is a rename on one file system.
  tmp=$(mktemp -d "$dir/.trex-install.XXXXXX") || fail "cannot write to $dir."
  trap 'rm -rf "$tmp"' EXIT
  trap 'exit 130' INT TERM HUP

  if [ -n "$file" ]; then
    cp "$file" "$tmp/trex" || fail "cannot read $file. Nothing changed."
  else
    download
  fi
  chmod 755 "$tmp/trex"
  got=$("$tmp/trex" -version) || fail "the new binary does not run on this system. Nothing changed."
  case $got in
    "trex v$version") ;;
    "trex "*) [ -z "$version" ] || fail "the new binary is '$got', not trex v$version. Nothing changed." ;;
    *) fail "the new binary is not trex. Nothing changed." ;;
  esac
  # A version without the skill cannot remove it later, so the one before does it now.
  if [ -x "$dir/trex" ] && ! "$tmp/trex" -skill show >/dev/null 2>&1; then
    # A link needs no space on the disk.
    ln -L "$dir/trex" "$tmp/before" 2>/dev/null || cp "$dir/trex" "$tmp/before" ||
      echo "The skill for agents stays: there is no space to remove it. Delete the folders skills/trex of your agents."
  fi
  mv -f "$tmp/trex" "$dir/trex" || fail "cannot write $dir/trex."
  if [ -x "$tmp/before" ]; then "$tmp/before" -skill remove 2>/dev/null || true; fi

  echo "Installed $got at $dir/trex."
  # It tells agents, such as Claude Code, that they run in trex.
  if [ "$skill" = 1 ]; then "$dir/trex" -skill install 2>"$tmp/skill" || grep '^trex:' "$tmp/skill" || true; fi
  echo "A trex that still runs keeps its version until you detach and start it again."
  found=$(command -v trex || true)
  if [ -z "$found" ]; then
    echo "Add $dir to your PATH to use the trex command."
  elif [ "$found" != "$dir/trex" ]; then
    echo "Your PATH finds another trex first: $found"
  fi
  command -v rex >/dev/null || echo "trex needs Rex: https://www.superlogical.com/rex"
}

# download puts the release binary at $tmp/trex and compares its checksum.
download() {
  case $(uname -m) in
    x86_64 | amd64) name=trex-linux-amd64 ;;
    aarch64 | arm64) name=trex-linux-arm64 ;;
    *) fail "there is no trex binary for the CPU $(uname -m), only for amd64 and arm64." ;;
  esac
  if [ -n "$version" ]; then from=$base/download/v$version; else from=$base/latest/download; fi
  command -v sha256sum >/dev/null || fail "sha256sum is necessary to check the download."
  echo "Downloading $name from $from"
  for f in SHA256SUMS "$name"; do
    if command -v curl >/dev/null; then
      curl -q -fsSL --retry 2 -o "$tmp/$f" "$from/$f"
    elif command -v wget >/dev/null; then
      wget -q -O "$tmp/$f" "$from/$f"
    else
      fail "curl or wget is necessary."
    fi || fail "cannot download $f. Check the version and your connection. Nothing changed."
  done
  want=$(awk -v f="$name" '$2 == f { print $1 }' "$tmp/SHA256SUMS")
  have=$(sha256sum < "$tmp/$name")
  [ -n "$want" ] && [ "${have%% *}" = "$want" ] || fail "the checksum of $name is wrong. Nothing changed."
  mv "$tmp/$name" "$tmp/trex"
}

main "$@"
