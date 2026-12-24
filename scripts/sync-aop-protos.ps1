#!/usr/bin/env pwsh
$ErrorActionPreference = "Stop"

$root = Split-Path -Parent $PSScriptRoot
if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    [Console]::Error.WriteLine("找不到 go：需要 Go 1.26+（winget install GoLang.Go 或 https://go.dev/dl/），装好后重开终端。")
    exit 1
}

Push-Location $root
try {
    & go run ./cmd/saker-gate -sync-aop-protos @args
    exit $LASTEXITCODE
}
finally {
    Pop-Location
}
