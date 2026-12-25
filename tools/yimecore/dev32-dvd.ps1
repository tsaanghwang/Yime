# Local Hyper-V only. Attach a pinned, read-only data DVD to one existing empty drive.
[CmdletBinding()]
param([Parameter(Mandatory)][ValidatePattern('^[0-9a-f]{64}$')][string]$Sha256,
      [Parameter(Mandatory)][string]$Commit)
$ErrorActionPreference = 'Stop'
$root = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..\..'))
$dir = Join-Path $root '.generated\test32'
$iso = Join-Path $dir 'test32.iso'
$vmId = [guid]'c13b228b-1097-4063-93db-ce9aebd324a5'
function Get-Dev32Target {
    $vm = Get-VM -Id $vmId -ErrorAction Stop
    if ($vm.Name -cne 'Yime-Dev-x64' -or $vm.Id -ne $vmId -or $vm.Generation -ne 2 -or
        $vm.State -ne 'Running' -or $vm.CheckpointType -ne 'Disabled' -or
        $vm.AutomaticCheckpointsEnabled -ne $false -or @(Get-VMSnapshot -VM $vm).Count) {
        throw 'Unexpected VM identity, state or checkpoint configuration'
    }
    $disk = @(Get-VMHardDiskDrive -VM $vm)
    $dvd = @(Get-VMDvdDrive -VM $vm)
    if ($disk.Count -ne 1 -or $disk[0].Path -ine 'C:\Hyper-V\Yime-Dev-x64\OS.vhdx' -or
        $dvd.Count -ne 1) { throw 'Unexpected storage topology' }
    return $dvd[0]
}
if ($env:COMPUTERNAME -ine 'MYCOMPUTER') { throw 'Wrong Hyper-V host' }
foreach ($path in @($root, "$root\.generated", $dir, $iso)) {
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
    $dvd = Get-Dev32Target
    if ($dvd.Path) { throw 'DVD occupied. No media was replaced.' }
    Set-VMDvdDrive -VMDvdDrive $dvd -Path $iso -ErrorAction Stop
    if ((Get-Dev32Target).Path -ine $iso) { throw 'DVD readback mismatch. Inspect manually.' }
    Write-Output 'Verified DVD attachment only. No installation, registration or guest execution.'
} finally { $stream.Dispose() }
