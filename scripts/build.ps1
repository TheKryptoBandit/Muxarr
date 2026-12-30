param(
    [switch]$SkipWeb
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

# Ensure user-installed Go is on PATH if not already
$localGo = Join-Path $env:LOCALAPPDATA "Programs\Go\bin"
if (Test-Path $localGo) {
    $env:Path = "$localGo;$env:Path"
}

if (-not $SkipWeb) {
    Write-Host "==> Building embedded Web UI..." -ForegroundColor Cyan
    Push-Location (Join-Path $root "web")
    npm run build
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    Pop-Location
}

$distDir = Join-Path $root "dist"
New-Item -ItemType Directory -Force -Path $distDir | Out-Null

$targets = @(
    @{ OS = "windows"; ARCH = "amd64"; Out = "muxarr-windows-amd64.exe" },
    @{ OS = "linux";   ARCH = "amd64"; Out = "muxarr-linux-amd64" },
    @{ OS = "linux";   ARCH = "arm64"; Out = "muxarr-linux-arm64" }
)

foreach ($t in $targets) {
    Write-Host "==> Building $($t.Out) ($($t.OS)/$($t.ARCH))..." -ForegroundColor Green
    $env:CGO_ENABLED = "0"
    $env:GOOS = $t.OS
    $env:GOARCH = $t.ARCH
    go build -trimpath -ldflags="-s -w" -o (Join-Path $distDir $t.Out) ./cmd/muxarr
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
}

Remove-Item Env:GOOS -ErrorAction SilentlyContinue
Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue

Write-Host "`nBuild complete! Artifacts in $distDir :" -ForegroundColor Cyan
Get-ChildItem $distDir | Format-Table Name, @{Name="SizeMB";Expression={[math]::Round($_.Length/1MB, 2)}} -AutoSize
