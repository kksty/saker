#!/usr/bin/env pwsh
$ErrorActionPreference = "Stop"

$root = Split-Path -Parent $PSScriptRoot
if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    [Console]::Error.WriteLine("找不到 go：需要 Go 1.26+（winget install GoLang.Go 或 https://go.dev/dl/），装好后重开终端。")
    exit 1
}

Push-Location $root
try {
    $forward = @($args)
    $hasTestFlags = $false
    $wantsHelp = $false
    foreach ($a in $forward) {
        if ($a -match '^-{1,2}test-flags(=|$)') { $hasTestFlags = $true }
        if ($a -match '^-{1,2}(h|help)$') { $wantsHelp = $true }
    }
    if (-not $hasTestFlags -and -not $wantsHelp) {
        $forward += @('-test-flags', '-p 1 -timeout 20m')
    }
    & go run ./cmd/saker-gate @forward
    exit $LASTEXITCODE
}
finally {
    Pop-Location
}
