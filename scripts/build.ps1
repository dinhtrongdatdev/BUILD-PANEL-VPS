# Builds the release bundle: frontend -> embedded into the Go binary ->
# cross-compiled for Linux -> dist\vpanel-<version>-linux.tar.gz
#
#   pwsh scripts\build.ps1 [-Version 0.1.0] [-SkipWeb]
param(
    [string]$Version = "0.1.0",
    [switch]$SkipWeb
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$dist = Join-Path $root 'dist'

function Invoke-Checked {
    param([string]$What, [scriptblock]$Command)
    # Windows PowerShell 5.1 turns a native program's stderr into error
    # records; under 'Stop' the first such line would abort the script and
    # hide the rest of the message. Print everything and judge by exit code.
    $prev = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try { & $Command 2>&1 | ForEach-Object { "$_" } | Out-Host } finally { $ErrorActionPreference = $prev }
    if ($LASTEXITCODE -ne 0) { throw "$What failed (exit $LASTEXITCODE)" }
}

if (-not $SkipWeb) {
    Write-Host "==> Building frontend"
    Push-Location (Join-Path $root 'web')
    try {
        if (-not (Test-Path 'node_modules')) { Invoke-Checked 'npm install' { npm install --no-audit --no-fund } }
        Invoke-Checked 'npm run build' { npm run build }
    } finally { Pop-Location }
}
if (-not (Test-Path (Join-Path $root 'internal\webui\dist\index.html'))) {
    throw "internal\webui\dist\index.html is missing: build the frontend first (run without -SkipWeb)."
}

Write-Host "==> Running tests"
Push-Location $root
try {
    Invoke-Checked 'go vet' { go vet ./... }
    Invoke-Checked 'go test' { go test ./... }

    New-Item -ItemType Directory -Force $dist | Out-Null
    Get-ChildItem $dist -File | Remove-Item -Force

    $saved = @{ CGO_ENABLED = $env:CGO_ENABLED; GOOS = $env:GOOS; GOARCH = $env:GOARCH }
    try {
        $env:CGO_ENABLED = '0'
        $env:GOOS = 'linux'
        foreach ($arch in 'amd64', 'arm64') {
            Write-Host "==> Compiling linux/$arch"
            $env:GOARCH = $arch
            $out = Join-Path $dist "vpanel-linux-$arch"
            Invoke-Checked "go build ($arch)" {
                go build -trimpath -ldflags "-s -w -X vpanel/internal/version.Version=$Version" -o $out ./cmd/vpanel
            }
        }
    } finally {
        $env:CGO_ENABLED = $saved.CGO_ENABLED; $env:GOOS = $saved.GOOS; $env:GOARCH = $saved.GOARCH
    }

    Copy-Item (Join-Path $root 'deploy\install.sh') (Join-Path $dist 'install.sh')

    # sha256sum-compatible manifest, LF line endings.
    $lines = foreach ($f in 'vpanel-linux-amd64', 'vpanel-linux-arm64', 'install.sh') {
        $h = (Get-FileHash -Algorithm SHA256 (Join-Path $dist $f)).Hash.ToLower()
        "$h  $f"
    }
    [IO.File]::WriteAllText((Join-Path $dist 'SHA256SUMS'), (($lines -join "`n") + "`n"))

    $bundle = "vpanel-$Version-linux.tar.gz"
    Invoke-Checked 'tar' { tar -czf (Join-Path $dist $bundle) -C $dist vpanel-linux-amd64 vpanel-linux-arm64 install.sh SHA256SUMS }

    Write-Host ""
    Write-Host "Bundle: $(Join-Path $dist $bundle)"
    Get-ChildItem $dist -File | Select-Object Name, @{ n = 'MB'; e = { [math]::Round($_.Length / 1MB, 2) } } | Format-Table -AutoSize
} finally { Pop-Location }
