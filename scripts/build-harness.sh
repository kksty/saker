#!/usr/bin/env sh
# Build the rc10 Hub + scan node from the independent saker/fixes fork.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)

command -v go >/dev/null 2>&1 || {
  echo "找不到 go：请安装 Go 1.26+ 并确保在 PATH 中。" >&2
  exit 1
}

# The resolver is itself a Go program that may need to download modules; give it
# the same fallback proxy as the build, or a cold cache fails before -Proxy is
# ever applied.
harness=$(GOPROXY="${GOPROXY:-https://goproxy.cn,direct}" \
  GOOS="$(go env GOHOSTOS)" GOARCH="$(go env GOHOSTARCH)" \
  go -C "$root" run ./cmd/saker-manifest -resolve-harness-dir "-repo=$root")
if [ "${1:-}" = "--resolve-only" ]; then
  printf '%s\n' "$harness"
  exit 0
fi

out="${1:-$root/bin/cyber-harness}"
# Relative -Out/-ScanOut are resolved against the repository root, exactly like
# scripts/build-harness.ps1; resolving against the caller's cwd made the two
# entry points disagree when invoked from another directory.
case "$out" in /*) ;; *) out="$root/$out" ;; esac
scan_out="${2:-$(dirname "$out")/cyber-scan}"
case "$scan_out" in /*) ;; *) scan_out="$root/$scan_out" ;; esac
mkdir -p "$(dirname "$out")" "$(dirname "$scan_out")"

cd "$harness"
tags="forceposix emptytemplates noembed osusergo sqlite"
# Cross-compiling for Windows must retain its native system DNS resolver too.
target_os="${GOOS:-$(go env GOOS)}"
if [ "$target_os" != "windows" ]; then tags="$tags netgo"; fi
# An existing GOPROXY wins; the fast mirror is only the fallback. This matches
# the PowerShell script, which also leaves an operator-set GOPROXY alone.
GOPROXY="${GOPROXY:-https://goproxy.cn,direct}" \
  go build -tags "$tags full" -o "$out" ./cmd/cyber-harness
GOPROXY="${GOPROXY:-https://goproxy.cn,direct}" \
  go build -tags "$tags" -o "$scan_out" ./cmd/cyber-scan
echo "ok: $out"
"$out" --version
"$scan_out" --version
