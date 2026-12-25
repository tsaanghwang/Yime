# Run only in a fresh child shell via run_checked.py. Never import Hyper-V.
[CmdletBinding()]
param([Parameter(Mandatory)][string]$Fixture)
$ErrorActionPreference = 'Stop'
$env:COMPUTERNAME = 'MYCOMPUTER'
Import-Module Microsoft.PowerShell.Utility
Import-Module Microsoft.PowerShell.Management
$PSModuleAutoLoadingPreference = 'None'
$dvdScript = Join-Path $Fixture 'tools\yimecore\dev32-dvd.ps1'
$media = (Get-ChildItem -LiteralPath (Join-Path $Fixture '.generated\test32\media') -Recurse -Filter 'test32.iso').FullName
$hash = (Get-FileHash -LiteralPath $media -Algorithm SHA256).Hash.ToLowerInvariant()
$commit = 'a' * 40
$fixtureState = @{writes=0;checks=0;reject=$false;network='off';switchName=''}
$attach = @{Action='Attach';Sha256=$hash;Commit=$commit;GuestCheck=$hash.Substring(0,12)}
function python {
    $fixtureState.checks++
    if($fixtureState.reject){throw 'Internal media verification failed'}
    if ($args[-1] -cne $commit -or $args[-3] -cne $hash -or $args[3] -ne 'verify') {throw 'test: verifier arguments'}
    Set-Variable -Name LASTEXITCODE -Value 0 -Scope 1
    @{sourceCommit=$commit;isoSHA256=$hash} | ConvertTo-Json
}
function Get-VMNetworkAdapter($VM) {
    if($fixtureState.network -eq 'unknown'){throw 'Network unknown'}
    [pscustomobject]@{Connected=($fixtureState.network -eq 'connected')
        SwitchName=$fixtureState.switchName;SwitchId=[guid]::Empty}
}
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
    try { & $dvdScript @attach }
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
$fixtureState.network = 'connected'
Assert-Denied 'Network connected'
$fixtureState.network = 'unknown'
Assert-Denied 'Network unknown'
$fixtureState.network = 'off'
$fixtureState.switchName = 'Default Switch'
Assert-Denied 'Network connected'
$fixtureState.switchName = ''
& $dvdScript | Out-Null
if($fixtureState.writes -or $fixtureState.checks){throw 'preflight reached attach path'}
$attach.GuestCheck = ''
Assert-Denied 'Missing media'
$attach.GuestCheck = $hash.Substring(0,12)
$fixtureState.reject = $true
Assert-Denied 'Internal media'
$fixtureState.reject = $false
& $dvdScript @attach | Out-Null
if ($fixtureState.checks -ne 2 -or $fixtureState.writes -ne 1 -or $fixtureState.dvdPath -ine $media) { throw 'test: mock attach failed' }
Write-Output 'PASS mocked DVD guards'
