$ErrorActionPreference = 'Stop'

$packages = @(
  './internal/api',
  './internal/lifecycle',
  './internal/verifier',
  './internal/store',
  './internal/decider',
  './internal/board',
  './internal/collab'
)

$cc = (& go env CC).Trim()
if (-not (Get-Command $cc -ErrorAction SilentlyContinue)) {
  Write-Error "race 检测需要 C 工具链（cgo）：找不到 '$cc'。请先安装 gcc/MinGW-w64，或改用 WSL/Docker。"
  exit 1
}

$env:CGO_ENABLED = '1'
& go test -race -count=1 -timeout 30m @packages
exit $LASTEXITCODE
