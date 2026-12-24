#!/usr/bin/env pwsh
param(
  [string]$Addr = "127.0.0.1:8080",
  [string]$Data = "./data",
  [string]$Project = "",
  [string]$Harness = "",
  [string]$Scan = "",
  [string]$Timeout = ""
)

$ErrorActionPreference = "Stop"
$go = Get-Command go -ErrorAction SilentlyContinue
if (-not $go) {
  $guess = "C:\Program Files\Go\bin"
  if (Test-Path (Join-Path $guess "go.exe")) { $env:Path = "$guess;$env:Path" }
  else { throw "go not found. Install Go 1.26+ (winget install GoLang.Go)." }
}

$goArgs = @("run", "./cmd/saker", "--addr", $Addr, "--data", $Data)
if ($Project -ne "") { $goArgs += @("--project", $Project) }
if ($Harness -ne "") { $goArgs += @("--harness", $Harness) }
if ($Scan -ne "") { $goArgs += @("--scan", $Scan) }
if ($Timeout -ne "") { $goArgs += @("--timeout", $Timeout) }

Write-Host "Saker -> http://$Addr" -ForegroundColor Red
& go @goArgs
