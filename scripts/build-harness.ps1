# Build the rc10 Hub + scan node from the independent saker/fixes fork.
# -Out names the Hub; -ScanOut defaults beside it.
param(
    [string]$HarnessDir = "",
    [string]$Out = "./bin/cyber-harness.exe",
    [string]$ScanOut = "",
    [string]$Proxy = "https://goproxy.cn,direct",
    [switch]$ResolveOnly
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot

$go = Get-Command go -ErrorAction SilentlyContinue
if (-not $go) { throw "找不到 go：请安装 Go 1.26+ 并确保在 PATH 中（新开一个终端再试）。" }

# The resolver below is itself a Go program that may need to download modules
# (cold cache / restricted network). Set the proxy before it runs, not only
# before the harness build, or -Proxy has no effect on the first failure.
$env:GOPROXY = if ($env:GOPROXY) { $env:GOPROXY } else { $Proxy }

# Resolve relative paths from the Saker root, using the gate's source precedence.
$targetOS = $env:GOOS
$targetArch = $env:GOARCH
try {
    # The resolver runs on the build host even when the output targets another OS.
    $env:GOOS = & go env GOHOSTOS
    $env:GOARCH = & go env GOHOSTARCH
    $harnessPath = & go -C $root run ./cmd/saker-manifest -resolve-harness-dir "-repo=$root" "-harness-dir=$HarnessDir"
    if ($LASTEXITCODE -ne 0 -or -not $harnessPath) { throw "无法解析 harness 源码目录" }
} finally {
    $env:GOOS = $targetOS
    $env:GOARCH = $targetArch
}
if ($ResolveOnly) { Write-Output $harnessPath; return }

if (-not [System.IO.Path]::IsPathRooted($Out)) { $Out = Join-Path $root $Out }
New-Item -ItemType Directory -Path (Split-Path -Parent $Out) -Force | Out-Null

if (-not $ScanOut) { $ScanOut = Join-Path (Split-Path -Parent $Out) 'cyber-scan.exe' }
if (-not [System.IO.Path]::IsPathRooted($ScanOut)) { $ScanOut = Join-Path $root $ScanOut }
New-Item -ItemType Directory -Path (Split-Path -Parent $ScanOut) -Force | Out-Null
$tags = "forceposix emptytemplates noembed osusergo sqlite"
# Windows' native resolver does not require CGO. Forcing netgo bypasses the
# system DNS cache/NRPT and can fail while ordinary Windows clients work.
$targetOS = $env:GOOS
if (-not $targetOS) { $targetOS = (& go env GOOS).Trim() }
if ($targetOS -ne "windows") { $tags += " netgo" }
Write-Host "building cyber-harness + cyber-scan from $harnessPath"
Push-Location $harnessPath
try {
    go build -tags "$tags full" -o $Out ./cmd/cyber-harness
    if ($LASTEXITCODE -ne 0) { throw 'Hub build failed' }
    go build -tags $tags -o $ScanOut ./cmd/cyber-scan
    if ($LASTEXITCODE -ne 0) { throw 'scan node build failed' }
} finally {
    Pop-Location
}
Write-Host "ok: $Out"
& $Out --version
& $ScanOut --version
