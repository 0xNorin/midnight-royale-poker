param(
    [switch]$Dev,
    [switch]$FixtureDemo,
    [long]$DemoSeed = 0,
    [switch]$NoSave
)

$exe = Join-Path $PSScriptRoot 'midnight-royale.exe'
if (-not (Test-Path $exe)) { $exe = Join-Path $PSScriptRoot 'bin\midnight-royale.exe' }
if (-not (Test-Path $exe)) { throw 'midnight-royale.exe was not found next to this script.' }

# Console sizing: the client needs at least 100x35 cells and Windows consoles
# open at 120x30, which lands the player on the "make the window bigger" screen.
# Grow the window before the client starts (best effort: some hosts refuse).
try {
    $size = $Host.UI.RawUI.WindowSize
    if ($size.Width -lt 110 -or $size.Height -lt 40) {
        $Host.UI.RawUI.WindowSize = New-Object System.Management.Automation.Host.Size(110, 40)
    }
} catch {
    Write-Host 'Could not resize this console. Minimum playable size: 100 x 35.' -ForegroundColor Yellow
}

$launchArgs = @()
if ($Dev) { $launchArgs += '--dev' }
if ($FixtureDemo) { $launchArgs += '--fixture-demo' }
if ($DemoSeed -ne 0) { $launchArgs += @('--demo-seed', $DemoSeed) }
if ($NoSave) { $launchArgs += '--no-save' }

& $exe @launchArgs
if ($LASTEXITCODE -ne 0) {
    Write-Host "Midnight Royale exited with code $LASTEXITCODE." -ForegroundColor Red
    Read-Host 'Press Enter to close'
}
exit $LASTEXITCODE
