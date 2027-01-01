param(
    [string]$Version = 'latest'
)

$ErrorActionPreference = 'Stop'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$repoOwner = 'HaoNgo232'
$repoName  = 'agy-byom-lite'
$assetName = 'agy-byom-lite.exe'
$sumsName  = 'SHA256SUMS.txt'

$apiUrl = if ($Version -eq 'latest') {
    "https://api.github.com/repos/$repoOwner/$repoName/releases/latest"
} else {
    "https://api.github.com/repos/$repoOwner/$repoName/releases/tags/$Version"
}

$headers = @{
    'User-Agent' = 'agy-byom-lite-installer'
    'Accept'     = 'application/vnd.github+json'
}

$tmpDir = Join-Path $env:TEMP ("agy-byom-lite-" + [guid]::NewGuid().ToString('N').Substring(0, 8))
New-Item -ItemType Directory -Force -Path $tmpDir | Out-Null

try {
    Write-Host "==> Checking GitHub Releases ($Version)..."
    $release = Invoke-RestMethod -Uri $apiUrl -Headers $headers -TimeoutSec 30

    $exeAsset = $release.assets | Where-Object { $_.name -eq $assetName } | Select-Object -First 1
    if (-not $exeAsset) {
        throw "Release '$($release.tag_name)' does not contain '$assetName'."
    }

    $sumsAsset = $release.assets | Where-Object { $_.name -eq $sumsName } | Select-Object -First 1
    if (-not $sumsAsset) {
        throw "Release '$($release.tag_name)' does not contain '$sumsName'."
    }

    $tmpExe  = Join-Path $tmpDir $assetName
    $tmpSums = Join-Path $tmpDir $sumsName

    Write-Host "==> Downloading $assetName ($($release.tag_name))..."
    Invoke-WebRequest -Uri $exeAsset.browser_download_url -OutFile $tmpExe -UseBasicParsing -Headers @{ 'User-Agent' = 'agy-byom-lite-installer' }

    Write-Host "==> Downloading $sumsName..."
    Invoke-WebRequest -Uri $sumsAsset.browser_download_url -OutFile $tmpSums -UseBasicParsing -Headers @{ 'User-Agent' = 'agy-byom-lite-installer' }

    Write-Host '==> Verifying SHA-256 checksum...'
    $expectedHash = $null
    foreach ($line in (Get-Content -Path $tmpSums)) {
        if ($line -match '^\s*([0-9a-fA-F]{64})\s+\*?(.+?)\s*$') {
            $hash = $matches[1].ToLowerInvariant()
            $name = $matches[2].Trim()
            if ($name -eq $assetName) {
                $expectedHash = $hash
                break
            }
        }
    }
    if (-not $expectedHash) {
        throw "Could not find a SHA-256 entry for '$assetName' in $sumsName."
    }

    $actualHash = (Get-FileHash -Path $tmpExe -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($actualHash -ne $expectedHash) {
        throw "SHA-256 mismatch for $assetName!`n  Expected: $expectedHash`n  Actual:   $actualHash"
    }
    Write-Host "    Checksum OK: $actualHash" -ForegroundColor Green

    Write-Host '==> Installing Antigravity BYOM Lite...'
    $proc = Start-Process -FilePath $tmpExe -ArgumentList 'install', '--open-studio' -Wait -PassThru
    if ($proc.ExitCode -ne 0) {
        throw "Installer exited with code $($proc.ExitCode)."
    }

    Write-Host ''
    Write-Host 'Antigravity BYOM Lite is installed and running!' -ForegroundColor Green
    Write-Host '  - BYOM Studio should open automatically (or click the tray icon).'
    Write-Host '  - Open Antigravity using your normal icon — no extra shortcut needed.'
    Write-Host '  - Uninstall anytime from Windows Settings > Apps > Installed apps.'
} finally {
    Remove-Item -Recurse -Force $tmpDir -ErrorAction SilentlyContinue
}
