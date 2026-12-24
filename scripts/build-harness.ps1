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

$env:GOPROXY = if ($env:GOPROXY) { $env:GOPROXY } else { $Proxy }

$targetOS = $env:GOOS
$targetArch = $env:GOARCH
try {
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
