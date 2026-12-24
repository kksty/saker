#!/usr/bin/env sh
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)

command -v go >/dev/null 2>&1 || {
  echo "找不到 go：请安装 Go 1.26+ 并确保在 PATH 中。" >&2
  exit 1
}

harness=$(GOPROXY="${GOPROXY:-https://goproxy.cn,direct}" \
  GOOS="$(go env GOHOSTOS)" GOARCH="$(go env GOHOSTARCH)" \
  go -C "$root" run ./cmd/saker-manifest -resolve-harness-dir "-repo=$root")
if [ "${1:-}" = "--resolve-only" ]; then
  printf '%s\n' "$harness"
  exit 0
fi

out="${1:-$root/bin/cyber-harness}"
case "$out" in /*) ;; *) out="$root/$out" ;; esac
scan_out="${2:-$(dirname "$out")/cyber-scan}"
case "$scan_out" in /*) ;; *) scan_out="$root/$scan_out" ;; esac
mkdir -p "$(dirname "$out")" "$(dirname "$scan_out")"

cd "$harness"
tags="forceposix emptytemplates noembed osusergo sqlite"
target_os="${GOOS:-$(go env GOOS)}"
if [ "$target_os" != "windows" ]; then tags="$tags netgo"; fi
GOPROXY="${GOPROXY:-https://goproxy.cn,direct}" \
  go build -tags "$tags full" -o "$out" ./cmd/cyber-harness
GOPROXY="${GOPROXY:-https://goproxy.cn,direct}" \
  go build -tags "$tags" -o "$scan_out" ./cmd/cyber-scan
echo "ok: $out"
"$out" --version
"$scan_out" --version
