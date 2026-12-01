param(
    [Parameter(Mandatory)]
    [ValidatePattern('^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$')]
    [string]$Tag,
    [Parameter(Mandatory)]
    [string]$InnoCompiler
)

$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot
$dist = Join-Path $root 'release-dist'
$portable = Join-Path $dist 'portable'
$setup = Join-Path $dist 'setup'
New-Item -ItemType Directory -Force $portable, $setup | Out-Null

Push-Location $root
try {
    $env:CGO_ENABLED = '0'
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    go test ./...
    if ($LASTEXITCODE) { throw 'Tests failed' }

    $versionFlags = "-s -w -X main.releaseVersion=$Tag"
    go build -trimpath -ldflags $versionFlags -o (Join-Path $portable 'janus-cli.exe') .
    if ($LASTEXITCODE) { throw 'CLI build failed' }

    foreach ($edition in 'portable', 'setup') {
        go build -trimpath -ldflags "$versionFlags -H windowsgui -X main.releaseEdition=$edition" -o (Join-Path $dist "$edition\Janus.exe") .
        if ($LASTEXITCODE) { throw "The $edition desktop build failed" }
    }
    Copy-Item (Join-Path $portable 'janus-cli.exe') $setup
    Copy-Item README.md $portable
    $zip = Join-Path $dist "Janus-Portable-$Tag.zip"
    Compress-Archive -Path (Join-Path $portable '*') -DestinationPath $zip -Force

    & $InnoCompiler "/DJanusVersion=$($Tag.Substring(1))" "/DJanusPayload=$setup" "/DJanusOutput=$dist" (Join-Path $PSScriptRoot 'Janus.iss')
    if ($LASTEXITCODE) { throw 'Setup compilation failed' }

    $artifacts = @($zip, (Join-Path $dist "Janus-Setup-$Tag.exe"))
    Get-FileHash -Algorithm SHA256 -LiteralPath $artifacts |
        ForEach-Object { "$($_.Hash.ToLowerInvariant())  $(Split-Path $_.Path -Leaf)" } |
        Set-Content -Encoding ascii (Join-Path $dist 'checksums.txt')
} finally {
    Pop-Location
}
