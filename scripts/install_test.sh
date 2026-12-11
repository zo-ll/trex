#!/bin/sh
# Tests install.sh with a release on the local disk. It needs curl, no network.
set -eu
install=$(cd "$(dirname "$0")" && pwd)/install.sh
t=$(mktemp -d)
trap 'rm -rf "$t"' EXIT
export HOME="$t/home" TREX_INSTALL_BASE_URL="file://$t/releases"
unset XDG_STATE_HOME
bin=$HOME/.local/bin/trex

release() { # folder version
  mkdir -p "$t/releases/$1"
  for arch in amd64 arm64; do
    cat > "$t/releases/$1/trex-linux-$arch" <<EOF
#!/bin/sh
if [ "\$1" = -skill ]; then
  case $2 in v1.*) exit 2 ;; esac # an old version does not know it
  [ "\$2" = show ] || echo "\$2" >> "$t/skill"
  exit
fi
echo trex $2
EOF
  done
  (cd "$t/releases/$1" && sha256sum trex-linux-* > SHA256SUMS)
}
run() { sh "$install" "$@" > "$t/out" 2>&1; }
die() { echo "install_test: $1"; cat "$t/out"; exit 1; }
is() { [ "$("$bin")" = "trex $1" ] || die "installed $("$bin"), want $1"; }
clean() { [ "$(ls -A "$HOME/.local/bin")" = "${1-trex}" ] || die "files stay: $(ls -A "$HOME/.local/bin")"; }

release latest/download v2.0.0
release download/v1.0.0 v1.0.0
release download/v0.2.3 v0.2.3
run || die "install"; is v2.0.0; clean
[ "$(cat "$t/skill")" = install ] || die "no skill for agents"
run --no-skill || die "install without the skill"; is v2.0.0; clean
[ "$(cat "$t/skill")" = install ] || die "a skill with --no-skill"
run --version v1.0.0 || die "install of a version"; is v1.0.0; clean
[ "$(tail -n 1 "$t/skill")" = remove ] || die "the skill stays with a version that cannot remove it"

# Each failure keeps the old binary.
if run --version 0.2.3; then die "a version that is too old"; fi; is v1.0.0; clean
if run --version 3.0.0; then die "a missing version"; fi; is v1.0.0; clean
release download/v4.0.0 v4.0.1
if run --version 4.0.0; then die "a wrong version"; fi; is v1.0.0; clean
echo more | tee -a "$t/releases/latest/download/trex-linux-amd64" >> "$t/releases/latest/download/trex-linux-arm64"
if run; then die "a wrong checksum"; fi; is v1.0.0; clean
printf '#!/bin/sh\necho other\n' > "$t/other"
if run --file "$t/other"; then die "another program"; fi; is v1.0.0; clean

printf '#!/bin/sh\necho trex abc-dirty\n' > "$t/build"
run --file "$t/build" || die "install of a file"; is abc-dirty; clean

mkdir -p "$HOME/.local/state/trex"
release download/v2.1.0 v2.1.0
run --version 2.1.0 || die "install before the uninstall"
[ "$(tail -n 1 "$t/skill")" = install ] || die "no skill after the old version"
run --uninstall || die "uninstall"; clean ""
[ "$(tail -n 1 "$t/skill")" = remove ] || die "the skill stays"
[ -d "$HOME/.local/state/trex" ] || die "the saved sessions are gone"
if run --uninstall; then die "a second uninstall"; fi
run --dir "$t/a b" --version 1.0.0 || die "install in another folder"
run --dir "$t/a b" --uninstall || die "uninstall in another folder"
[ -z "$(ls -A "$t/a b")" ] || die "files stay in the other folder"
run --dir "$t/it's" --version 1.0.0 || die "install in a folder with an apostrophe"
make -C "$(dirname "$install")/.." uninstall INSTALL_DIR="$t/it's" > "$t/out" 2>&1 || die "make uninstall"
[ -z "$(ls -A "$t/it's")" ] || die "files stay after make uninstall"
echo "install_test: ok"
