# Local Hyper-V only. Attach a pinned, read-only data DVD to one existing empty drive.
[CmdletBinding()]
param([ValidateSet('Preflight','Attach')][string]$Action='Preflight',
      [string]$Sha256, [string]$Commit, [string]$GuestCheck)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 2.0
$root = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..\..'))
$vmId = [guid]'c13b228b-1097-4063-93db-ce9aebd324a5'
function Get-Dev32Target {
    $vm = Get-VM -Id $vmId -ErrorAction Stop
    if ($vm.Name -cne 'Yime-Dev-x64' -or $vm.Id -ne $vmId -or $vm.Generation -ne 2 -or
        $vm.State -ne 'Running' -or $vm.CheckpointType -ne 'Disabled' -or
        $vm.AutomaticCheckpointsEnabled -ne $false -or @(Get-VMSnapshot -VM $vm).Count) {
        throw 'Unexpected VM identity, state or checkpoint configuration'
    }
    foreach($nic in @(Get-VMNetworkAdapter -VM $vm -ErrorAction Stop)) {
        # Link down, a missing IP or an offline guest OS does not prove isolation.
        if ($nic.Connected -ne $false -or $nic.SwitchName -or
            ($nic.SwitchId -and [guid]$nic.SwitchId -ne [guid]::Empty)) {
            throw 'Network connected or not verifiably detached. No configuration was changed.'
        }
    }
    $disk = @(Get-VMHardDiskDrive -VM $vm)
    $dvd = @(Get-VMDvdDrive -VM $vm)
    if ($disk.Count -ne 1 -or $disk[0].Path -ine 'C:\Hyper-V\Yime-Dev-x64\OS.vhdx' -or
        $dvd.Count -ne 1) { throw 'Unexpected storage topology' }
    return $dvd[0]
}
if ($env:COMPUTERNAME -ine 'MYCOMPUTER') { throw 'Wrong Hyper-V host' }
$dvd = Get-Dev32Target
if ($dvd.Path) { throw 'DVD occupied. No media was replaced.' }
if ($Action -eq 'Preflight') {
    Write-Output 'Host preflight passed: fixed offline VM, single OS disk, no checkpoints, empty DVD. Guest checks still required.'
    return
}
if ($Sha256 -cnotmatch '^[a-f0-9]{64}$' -or $Commit -cnotmatch '^[a-f0-9]{40}$' -or
    $GuestCheck -cne $Sha256.Substring(0,12)) {throw 'Missing media identity or guest check'}
$base = Join-Path $root '.generated\test32'
$dir = Join-Path "$base\media" $Sha256
$iso = Join-Path $dir 'test32.iso'
foreach ($path in @($root, "$root\.generated", $base, "$base\media", $dir, $iso, "$dir\receipt.json")) {
    if ((Get-Item -LiteralPath $path -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) {
        throw 'Linked media path'
    }
}
$receipt = Get-Content -LiteralPath "$dir\receipt.json" -Raw -Encoding UTF8 | ConvertFrom-Json
if ($receipt.sourceCommit -cne $Commit -or $receipt.isoSHA256 -cne $Sha256 -or
    $receipt.schema -cne 'yime-dev32-data-v1') { throw 'Media receipt mismatch' }
$stream = [IO.File]::Open($iso, 'Open', 'Read', 'Read')
try {
    if ((Get-FileHash -InputStream $stream -Algorithm SHA256).Hash -ine $Sha256) { throw 'ISO changed' }
    # Re-read all identities from the actual image under the non-writable lease,
    # including direct PowerShell invocation. Never invoke anything on the disc.
    $proof = & python -X utf8 (Join-Path $PSScriptRoot 'dev32.py') verify --sha256 $Sha256 --expect-commit $Commit
    if ($LASTEXITCODE -ne 0) { throw 'Internal media verification failed' }
    $validated = ($proof -join [Environment]::NewLine) | ConvertFrom-Json
    if ($validated.sourceCommit -cne $Commit -or $validated.isoSHA256 -cne $Sha256) {throw 'Verifier pin mismatch'}
    $dvd = Get-Dev32Target
    if ($dvd.Path) { throw 'DVD occupied. No media was replaced.' }
    Set-VMDvdDrive -VMDvdDrive $dvd -Path $iso -ErrorAction Stop
    if ((Get-Dev32Target).Path -ine $iso) { throw 'DVD readback mismatch. Inspect manually.' }
    Write-Output 'Verified DVD attachment only. No installation, registration or guest execution.'
} finally { $stream.Dispose() }
