#!/usr/bin/env pwsh
#Requires -Version 7.0

[CmdletBinding()]
param(
    [ValidateSet("windows/amd64")]
    [string]$Platform = "windows/amd64",

    # Gitee personal access token. May also be supplied via OPENTOOLS_GITEE_TOKEN.
    [string]$GiteeToken = "",

    # Gitee repository, e.g. dogge2333/opentools-store.
    [string]$GiteeRepo = "dogge2333/opentools-store",

    # Branch to publish to.
    [string]$Branch = "master",

    # Skip uploading to Gitee; only generate the local store directory.
    [switch]$SkipUpload,

    # Skip Go builds (reuse existing executables under build\plugins).
    [switch]$SkipBuild,

    # Publisher identity and stable Ed25519 key used for catalog/package signatures.
    [string]$Publisher = "opentool-kit",
    [string]$KeyPath = ".publisher/ed25519.key",

    # Optional exact source/base override. Defaults to local paths for -SkipUpload
    # and to the Gitee raw URL when uploading.
    [string]$CatalogSource = "",
    [string]$PackageBase = ""
)

Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"
$PSNativeCommandUseErrorActionPreference = $true
$OutputEncoding = [System.Text.UTF8Encoding]::new($false)
[Console]::OutputEncoding = $OutputEncoding

$root = $PSScriptRoot
$outDir = Join-Path $root "store"
$packagesDir = Join-Path $outDir "packages"
$pluginRoot = Join-Path $root "build\plugins"
$pluginList = (Get-Content -LiteralPath (Join-Path $root "tools\plugins.json") -Raw |
    ConvertFrom-Json).plugins
if (-not $pluginList -or $pluginList.Count -eq 0) {
    throw "No plugins defined in tools\plugins.json."
}

if (-not $GiteeToken) {
    $GiteeToken = $env:OPENTOOLS_GITEE_TOKEN
}
if (-not $SkipUpload -and -not $GiteeToken) {
    throw "Gitee token required: pass -GiteeToken or set OPENTOOLS_GITEE_TOKEN."
}

function Invoke-Checked {
    param(
        [Parameter(Mandatory)]
        [scriptblock]$Command,
        [Parameter(Mandatory)]
        [string]$Label
    )
    Write-Host "`n==> $Label" -ForegroundColor Cyan
    & $Command
    if ($LASTEXITCODE -ne 0) {
        throw "$Label failed with exit code $LASTEXITCODE."
    }
}

$extension = if ($Platform.StartsWith("windows/")) { ".exe" } else { "" }

Write-Host "opentool-kit store publish" -ForegroundColor White
Write-Host "  platform : $Platform"
Write-Host "  repo     : $(if ($SkipUpload) { '(local only)' } else { $GiteeRepo })"
Write-Host "  output   : $outDir"

if (-not $SkipBuild) {
    Invoke-Checked {
        Set-Location $root
        if (Test-Path -LiteralPath $pluginRoot) {
            Remove-Item -LiteralPath $pluginRoot -Recurse -Force
        }
        New-Item -ItemType Directory -Path $pluginRoot -Force | Out-Null
        $goos, $goarch = $Platform.Split("/")
        foreach ($plugin in $pluginList) {
            $env:GOOS = $goos
            $env:GOARCH = $goarch
            $env:CGO_ENABLED = "0"
            $output = Join-Path $pluginRoot ($plugin.output + $extension)
            & go build -trimpath -ldflags="-s -w" -o $output "./cmd/plugins/$($plugin.name)"
            if ($LASTEXITCODE -ne 0) {
                throw "Plugin build failed: $($plugin.name)"
            }
        }
        Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED -ErrorAction SilentlyContinue
    } "Plugin builds"
}

# Package every plugin: run describe to build the manifest, zip exe + manifest.
New-Item -ItemType Directory -Path $packagesDir -Force | Out-Null
$catalogTools = @()
Add-Type -AssemblyName System.IO.Compression
Add-Type -AssemblyName System.IO.Compression.FileSystem

foreach ($plugin in $pluginList) {
    $executable = $plugin.output + $extension
    $source = Join-Path $pluginRoot $executable
    if (-not (Test-Path -LiteralPath $source -PathType Leaf)) {
        throw "Plugin executable missing: $source (build first or drop -SkipBuild)"
    }
    $description = (& $source describe) | ConvertFrom-Json
    if ($LASTEXITCODE -ne 0) {
        throw "Plugin describe failed: $($plugin.output)"
    }
    if (-not $description.version) {
        throw "Plugin $($plugin.output) did not report a version"
    }
    $packageName = "$($plugin.output)-$($description.version).zip"
    $manifest = [ordered]@{
        schemaVersion = 1
        protocolVersion = 2
        platform = $Platform
        executable = $executable
        author = $plugin.author
        homepage = $plugin.homepage
        license = "MIT"
        definition = $description
    }
    $stagingDir = Join-Path $pluginRoot ("package-" + $plugin.output)
    if (Test-Path -LiteralPath $stagingDir) {
        Remove-Item -LiteralPath $stagingDir -Recurse -Force
    }
    New-Item -ItemType Directory -Path $stagingDir -Force | Out-Null
    Copy-Item -LiteralPath $source -Destination (Join-Path $stagingDir $executable) -Force
    $manifest | ConvertTo-Json -Depth 100 |
        Set-Content -LiteralPath (Join-Path $stagingDir "manifest.json") -Encoding utf8NoBOM
    $archive = Join-Path $packagesDir $packageName
    if (Test-Path -LiteralPath $archive) {
        Remove-Item -LiteralPath $archive -Force
    }
    $zip = [System.IO.Compression.ZipFile]::Open($archive, [System.IO.Compression.ZipArchiveMode]::Create)
    try {
        foreach ($name in @("manifest.json", $executable)) {
            [System.IO.Compression.ZipFileExtensions]::CreateEntryFromFile(
                $zip,
                (Join-Path $stagingDir $name),
                $name,
                [System.IO.Compression.CompressionLevel]::Optimal
            ) | Out-Null
        }
    } finally {
        $zip.Dispose()
    }
    $hash = (Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash.ToLowerInvariant()
    $size = (Get-Item -LiteralPath $archive).Length
    $catalogTools += [ordered]@{
        definition = $description
        platform = $Platform
        protocolVersion = 2
        author = $plugin.author
        homepage = $plugin.homepage
        license = "MIT"
        downloadUrl = "packages/$packageName"
        sha256 = $hash
        size = $size
        compatible = $true
        installed = $false
        updateAvailable = $false
    }
    Write-Host "  packaged $packageName ($size bytes)"
}

$catalog = [ordered]@{
    schemaVersion = 1
    generatedAt = (Get-Date).ToUniversalTime().ToString("o")
    tools = $catalogTools
}
$catalogPath = Join-Path $outDir "catalog.json"
$catalog | ConvertTo-Json -Depth 100 |
    Set-Content -LiteralPath $catalogPath -Encoding utf8NoBOM

$signCatalogSource = $CatalogSource
$signPackageBase = $PackageBase
if (-not $signCatalogSource) {
    if ($SkipUpload) {
        $signCatalogSource = (Resolve-Path -LiteralPath $catalogPath).Path
    } else {
        $signCatalogSource = "https://gitee.com/$GiteeRepo/raw/$Branch/catalog.json"
    }
}
if (-not $signPackageBase) {
    if ($SkipUpload) {
        $signPackageBase = (Resolve-Path -LiteralPath $outDir).Path
    } else {
        $signPackageBase = "https://gitee.com/$GiteeRepo/raw/$Branch"
    }
}
$resolvedKeyPath = if ([IO.Path]::IsPathRooted($KeyPath)) { $KeyPath } else { Join-Path $root $KeyPath }
$signJson = & go -C $root run ./cmd/store-sign `
    -publisher $Publisher `
    -key $resolvedKeyPath `
    -catalog $catalogPath `
    -catalog-source $signCatalogSource `
    -package-base $signPackageBase
if ($LASTEXITCODE -ne 0) {
    throw "Store signing failed with exit code $LASTEXITCODE."
}
$signInfo = ($signJson -join "`n") | ConvertFrom-Json
Write-Host "  signed by $($signInfo.publisher)" -ForegroundColor DarkGray
Write-Host "  fingerprint $($signInfo.fingerprint)" -ForegroundColor DarkGray
Write-Host "`nLocal signed store generated: $outDir" -ForegroundColor Green

if ($SkipUpload) {
    Write-Host "Upload skipped (-SkipUpload)." -ForegroundColor Yellow
    return
}

# Publish to Gitee via the contents API. Creating a file uses POST; updating
# an existing file requires PUT with the current blob SHA.
function Publish-GiteeFile {
    param(
        [Parameter(Mandatory)]
        [string]$Repo,
        [Parameter(Mandatory)]
        [string]$Token,
        [Parameter(Mandatory)]
        [string]$Branch,
        [Parameter(Mandatory)]
        [string]$Path,
        [Parameter(Mandatory)]
        [string]$LocalFile,
        [Parameter(Mandatory)]
        [string]$Message
    )
    $content = [Convert]::ToBase64String([IO.File]::ReadAllBytes($LocalFile))
    $apiUrl = "https://gitee.com/api/v5/repos/$Repo/contents/$Path"
    $existing = $null
    $getUrl = "https://gitee.com/api/v5/repos/$Repo/contents/$Path" + "?access_token=$Token&ref=$Branch"
    $getResp = curl.exe -s -w "`n%{http_code}" --noproxy "*" --max-time 30 $getUrl
    $lines = $getResp -split "`n"
    $statusCode = $lines[-1]
    if ($statusCode -eq "200") {
        $existing = ($lines[0..($lines.Count - 2)] -join "`n") | ConvertFrom-Json
    }
    $payload = @{
        access_token = $Token
        content = $content
        branch = $Branch
        message = $Message
    }
    if ($existing) {
        $payload.sha = $existing.sha
        $method = "PUT"
    } else {
        $method = "POST"
    }
    $json = $payload | ConvertTo-Json -Depth 3
    $tempJson = New-TemporaryFile
    $json | Set-Content -LiteralPath $tempJson -Encoding utf8NoBOM
    try {
        $resp = curl.exe -s -w "`n%{http_code}" -X $method --noproxy "*" --max-time 120 `
            -H "Content-Type: application/json" --data-binary "@$tempJson" $apiUrl
        $lines = $resp -split "`n"
        $statusCode = $lines[-1]
        $body = $lines[0..($lines.Count - 2)] -join "`n"
        if ($statusCode -ne "200" -and $statusCode -ne "201") {
            throw "Gitee upload failed for $Path (HTTP $statusCode): $body"
        }
        if ($existing) {
            Write-Host "  updated $Path"
        } else {
            Write-Host "  created $Path"
        }
    } finally {
        Remove-Item -LiteralPath $tempJson -Force -ErrorAction SilentlyContinue
    }
}

Write-Host "`nPublishing to gitee.com/$GiteeRepo ($Branch)" -ForegroundColor Cyan
Publish-GiteeFile -Repo $GiteeRepo -Token $GiteeToken -Branch $Branch `
    -Path "catalog.json" -LocalFile $catalogPath -Message "publish catalog"
Publish-GiteeFile -Repo $GiteeRepo -Token $GiteeToken -Branch $Branch `
    -Path "catalog.json.sig" -LocalFile ($catalogPath + ".sig") -Message "publish catalog signature"
foreach ($plugin in $pluginList) {
    $executable = $plugin.output + $extension
    $description = (& (Join-Path $pluginRoot $executable) describe) | ConvertFrom-Json
    $packageName = "$($plugin.output)-$($description.version).zip"
    $packagePath = Join-Path $packagesDir $packageName
    Publish-GiteeFile -Repo $GiteeRepo -Token $GiteeToken -Branch $Branch `
        -Path "packages/$packageName" -LocalFile $packagePath `
        -Message "publish $packageName"
    Publish-GiteeFile -Repo $GiteeRepo -Token $GiteeToken -Branch $Branch `
        -Path "packages/$packageName.sig" -LocalFile ($packagePath + ".sig") `
        -Message "publish $packageName signature"
}

Write-Host "`nPublished. Store URL:" -ForegroundColor Green
Write-Host "  https://gitee.com/$GiteeRepo/raw/$Branch/catalog.json"
