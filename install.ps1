$ErrorActionPreference = 'Stop'

foreach ($cmd in @('git', 'go')) {
    if (-not (Get-Command $cmd -ErrorAction SilentlyContinue)) {
        throw "Missing required tool '$cmd'. Install it first and re-run."
    }
}

$repoUrl = 'https://github.com/HaoNgo232/agy-byom-lite.git'
$binDir  = Join-Path $env:LOCALAPPDATA 'agy-byom\bin'
$tmpDir  = Join-Path $env:TEMP ("agy-byom-lite-" + [guid]::NewGuid().ToString('N').Substring(0, 8))

Write-Host '==> Stopping existing BYOM-Lite service (if any)...'
Stop-ScheduledTask -TaskName 'BYOM-Lite' -ErrorAction SilentlyContinue
Get-Process -Name 'agy-byom*' -ErrorAction SilentlyContinue | Stop-Process -Force
Start-Sleep -Milliseconds 400

try {
    Write-Host "==> Cloning $repoUrl..."
    git clone --depth 1 $repoUrl $tmpDir | Out-Null

    Push-Location $tmpDir
    try {
        Remove-Item -Recurse -Force 'internal\plugin\dist' -ErrorAction SilentlyContinue
        Copy-Item -Recurse -Force 'plugin' 'internal\plugin\dist'

        New-Item -ItemType Directory -Force -Path $binDir | Out-Null
        $cliExe  = Join-Path $binDir 'agy-byom.exe'
        $trayExe = Join-Path $binDir 'agy-byom-tray.exe'

        Write-Host '==> Building agy-byom.exe & agy-byom-tray.exe...'
        go build -trimpath -ldflags='-s -w' -o $cliExe .\cmd\agy-byom
        if ($LASTEXITCODE -ne 0) { throw 'go build agy-byom.exe failed' }

        go build -trimpath -ldflags='-s -w -H windowsgui' -o $trayExe .\cmd\agy-byom
        if ($LASTEXITCODE -ne 0) { throw 'go build agy-byom-tray.exe failed' }
    } finally {
        Pop-Location
    }

    Write-Host '==> Installing launcher, desktop shortcut & studio plugin...'
    & (Join-Path $binDir 'agy-byom.exe') install
    & (Join-Path $binDir 'agy-byom.exe') install-plugin

    Write-Host '==> Registering BYOM-Lite tray scheduled task...'
    $vbs = Join-Path $env:APPDATA 'Microsoft\Windows\Start Menu\Programs\Startup\agy-byom.vbs'
    New-Item -ItemType Directory -Force -Path (Split-Path $vbs) | Out-Null
    @"
Set WshShell = CreateObject("WScript.Shell")
WshShell.Run """$binDir\agy-byom-tray.exe"" serve", 0, False
"@ | Set-Content -Path $vbs -Encoding ASCII

    $action    = New-ScheduledTaskAction -Execute 'wscript.exe' -Argument "`"$vbs`""
    $trigger   = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME
    $principal = New-ScheduledTaskPrincipal -UserId $env:USERNAME -LogonType Interactive -RunLevel Limited
    Register-ScheduledTask -TaskName 'BYOM-Lite' -Action $action -Trigger $trigger -Principal $principal -Force | Out-Null
    Start-ScheduledTask -TaskName 'BYOM-Lite'

    Write-Host ''
    Write-Host 'Done! Open http://127.0.0.1:24180/studio to configure, then launch "Antigravity (BYOM)" from your Desktop.' -ForegroundColor Green
} finally {
    Remove-Item -Recurse -Force $tmpDir -ErrorAction SilentlyContinue
}
