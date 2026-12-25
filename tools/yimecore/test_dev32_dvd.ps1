# Run only in a fresh child shell via run_checked.py. Never import Hyper-V.
[CmdletBinding()]
param([Parameter(Mandatory)][string]$Fixture)
$ErrorActionPreference = 'Stop'
$env:COMPUTERNAME = 'MYCOMPUTER'
Import-Module Microsoft.PowerShell.Utility
Import-Module Microsoft.PowerShell.Management
$PSModuleAutoLoadingPreference = 'None'
$dvdScript = Join-Path $Fixture 'tools\yimecore\dev32-dvd.ps1'
$media = Join-Path $Fixture '.generated\test32\test32.iso'
$hash = (Get-FileHash -LiteralPath $media -Algorithm SHA256).Hash.ToLowerInvariant()
$commit = 'a' * 40
$fixtureState = @{writes=0}
function Get-VM($Id) {
    if ($Id -ne [guid]'c13b228b-1097-4063-93db-ce9aebd324a5') { throw 'test: incorrect id' }
    [pscustomobject]@{Id=$Id;Name=$fixtureState.name;Generation=2;State='Running'
        CheckpointType='Disabled';AutomaticCheckpointsEnabled=$false}
}
function Get-VMSnapshot($VM) { if ($fixtureState.snapshot) { 'existing' } }
function Get-VMHardDiskDrive($VM) { [pscustomobject]@{Path=$fixtureState.diskPath} }
function Get-VMDvdDrive($VM) { [pscustomobject]@{Path=$fixtureState.dvdPath} }
function Set-VMDvdDrive($VMDvdDrive, $Path) {
    $fixtureState.writes++
    if ($Path -ine $media) { throw 'test: wrong media' }
    $fixtureState.dvdPath = $Path
}
function Assert-Denied([string]$Reason) {
    try { & $dvdScript -Sha256 $hash -Commit $commit }
    catch {
        if ($_.Exception.Message.StartsWith($Reason) -and $fixtureState.writes -eq 0) { return }
        throw
    }
    throw "test: expected rejection $Reason"
}
$fixtureState.name = 'Other'
$fixtureState.diskPath = 'C:\Hyper-V\Yime-Dev-x64\OS.vhdx'
$fixtureState.dvdPath = $null
$fixtureState.snapshot = $false
Assert-Denied 'Unexpected VM'
$fixtureState.name = 'Yime-Dev-x64'
$fixtureState.snapshot = $true
Assert-Denied 'Unexpected VM'
$fixtureState.snapshot = $false
$fixtureState.diskPath = 'C:\other.vhdx'
Assert-Denied 'Unexpected storage'
$fixtureState.diskPath = 'C:\Hyper-V\Yime-Dev-x64\OS.vhdx'
$fixtureState.dvdPath = 'occupied.iso'
Assert-Denied 'DVD occupied'
$fixtureState.dvdPath = $null
& $dvdScript -Sha256 $hash -Commit $commit | Out-Null
if ($fixtureState.writes -ne 1 -or $fixtureState.dvdPath -ine $media) { throw 'test: mock attach failed' }
Write-Output 'PASS mocked DVD guards'
