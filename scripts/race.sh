#!/usr/bin/env bash
set -uo pipefail

packages=(
  ./internal/api
  ./internal/lifecycle
  ./internal/verifier
  ./internal/store
  ./internal/decider
  ./internal/board
  ./internal/collab
)

usage() {
  cat <<'EOF'
用法: scripts/race.sh

对与 make race / scripts/race.ps1 相同的包跑 go test -race。
需要 CGO_ENABLED=1 可用的 C 工具链（gcc）。本脚本不修改任何项目数据。
EOF
}

if [ "${1:-}" = "--help" ] || [ "${1:-}" = "-h" ]; then
  usage
  exit 0
fi
if [ $# -gt 0 ]; then
  echo "未知参数: $1（可用 --help）" >&2
  exit 2
fi

cc=$(go env CC)
if ! command -v "$cc" >/dev/null 2>&1; then
  echo "race 检测需要 C 工具链（cgo）：找不到 '$cc'。" >&2
  echo "请用 WSL/容器/Linux 跑同一脚本，或安装 MinGW-w64（见 CONTRIBUTING）。" >&2
  exit 1
fi

export CGO_ENABLED=1
exec go test -race -count=1 -timeout 30m "${packages[@]}"
