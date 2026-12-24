#!/usr/bin/env sh
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)

command -v go >/dev/null 2>&1 || {
  echo "找不到 go：需要 Go 1.26+（Debian/Ubuntu: sudo apt-get install -y golang-go，或按 https://go.dev/dl/ 安装官方 tarball 并把 bin 加入 PATH）。" >&2
  exit 1
}

cd "$root"
exec go run ./cmd/saker-gate -sync-aop-protos "$@"
