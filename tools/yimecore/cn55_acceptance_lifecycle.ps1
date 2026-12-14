#requires -Version 7.4
# Scoped acceptance only. Default Plan verifies files without executing them.
[CmdletBinding(SupportsShouldProcess, ConfirmImpact='High')]
param(
    [ValidateSet('Plan','Install','Withdraw','Cleanup')][string]$Operation='Plan',
    [ValidateSet('MyComputer','WIN-JTKUT7KBVN7','HuashuoNotebook','HostedWindows')][string]$Device=$env:COMPUTERNAME,
    [Parameter(Mandatory=$true)][string]$PackageDirectory,
    [ValidatePattern('^[0-9a-fA-F]{64}$')][string]$HostedInventorySha256
)
Set-StrictMode -Version Latest
$ErrorActionPreference='Stop'
$installerName='Yime18uProductRegistration.exe'
$dllName='YimeTextService18u.dll'
$identityName='YimeCore 18u CN55 Acceptance'
$root=Join-Path 'C:\Program Files' $identityName
$release=@{
    MyComputer=@{ Arch='x64'; Os='X64'; Commit='517a2c92575c667c3392b6aa0c8e7fc1fc57d783'; Inventory='2220c0c31eef5e81cc84d9e0868ec396ca729b5163d5b16b134bd46dda207958' }
    'WIN-JTKUT7KBVN7'=@{ Arch='x64'; Os='X64'; Commit='147c0477452ce39e8835c2946e998e7c3e852537'; Inventory='2a808e0cb2a5616a52683bff7212e48c07983d3bf45956a8f88c44aa1468c717' }
    HuashuoNotebook=@{ Arch='arm64'; Os='Arm64'; Commit='b3e0f6d94dc5be4fccd4a739f8a0be74028a912a'; Inventory='5ee3bc039fbde7377debfb2626be339f69adb77da9f9b1ed6417243bac85af4e' }
}[$Device]
$hosted=$Device -ceq 'HostedWindows'
if($hosted){
    if($env:GITHUB_ACTIONS -cne 'true' -or $env:RUNNER_ENVIRONMENT -cne 'github-hosted' -or
       $env:GITHUB_REPOSITORY -cne 'tsaanghwang/Yime' -or $env:GITHUB_REF -cne 'refs/heads/validation/cn55-registration-20261214' -or
       $env:GITHUB_SHA -cnotmatch '^[0-9a-f]{40}$' -or -not $HostedInventorySha256 -or
       -not [IO.Path]::IsPathFullyQualified($env:RUNNER_TEMP)){throw 'Outside the scoped hosted CN55 validation job'}
    $runnerTemp=(Resolve-Path -LiteralPath $env:RUNNER_TEMP).Path
    if($runnerTemp -ieq [IO.Path]::GetPathRoot($runnerTemp)){throw 'Runner temp is a drive root'}
    $root=Join-Path $runnerTemp $identityName
    $release=@{Arch='x64';Os='X64';Commit=$env:GITHUB_SHA;Inventory=$HostedInventorySha256.ToLowerInvariant()}
}elseif($HostedInventorySha256){throw 'Hosted inventory not allowed for a device package'}
$admins=@('S-1-5-18','S-1-5-32-544','S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464')

function Assert-Plain([string]$Path) {
    for($item=Get-Item -LiteralPath $Path -Force; $null -ne $item; ){
        if($item.Attributes -band [IO.FileAttributes]::ReparsePoint){throw "Linked path: $($item.FullName)"}
        if($item -is [IO.FileInfo]){$item=$item.Directory}else{$item=$item.Parent}
    }
}
function Assert-Protected([string]$Path) {
    Assert-Plain $Path
    # Disposable harness uses its separately guarded runner-temp installation.
    # Never change the production/device ACL check.
    if($hosted){return}
    $acl=Get-Acl -LiteralPath $Path
    if($acl.GetOwner([Security.Principal.SecurityIdentifier]).Value -notin $admins){throw "Untrusted owner: $Path"}
    foreach($a in $acl.GetAccessRules($true,$true,[Security.Principal.SecurityIdentifier])){
        if($a.AccessControlType -eq 'Allow' -and ([int]$a.FileSystemRights -band 0xD0156) -and
           -not ($a.PropagationFlags -band [Security.AccessControl.PropagationFlags]::InheritOnly) -and
           $a.IdentityReference.Value -notin $admins){throw "Untrusted write access: $Path"}
    }
}
function Assert-File([string]$Path,$Record) {
    Assert-Plain $Path
    $file=Get-Item -LiteralPath $Path -Force
    if($file -isnot [IO.FileInfo] -or $file.Length -ne $Record.bytes -or
       (Get-FileHash -LiteralPath $Path).Hash -ine $Record.sha256){throw "File differs from verified inventory: $Path"}
}
function Read-Inventory([string]$Path) {
    Assert-Plain $Path
    $raw=[IO.File]::ReadAllBytes($Path)
    if($raw.Length -gt 65536 -or [Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($raw)) -ine $release.Inventory){
        throw 'Inventory does not match the pinned acceptance package'
    }
    $files=[Text.Encoding]::UTF8.GetString($raw) | ConvertFrom-Json -AsHashtable
    if($files.Count -ne 42){throw 'Unexpected acceptance inventory count'}
    foreach($rel in $files.Keys){
        if($rel -notmatch '^[a-zA-Z0-9._ /-]+$' -or ($rel.Split('/') | Where-Object {$_ -in @('','.','..')}) -or
           $files[$rel].sha256 -notmatch '^[a-f0-9]{64}$' -or $files[$rel].bytes -le 0){throw 'Invalid inventory record'}
    }
    return $files
}
function Get-Baseline {
    $old='{6DFACE1F-562E-4773-A9D6-D5753A314711}'
    $records=[Collections.Generic.List[string]]::new()
    foreach($h in @('HKCU','HKLM')){foreach($v in @('32','64')){foreach($p in @('SOFTWARE\Classes\CLSID','SOFTWARE\Microsoft\CTF\TIP')){
        $out=& "$env:SystemRoot\System32\reg.exe" query "$h\$p\$old" /s "/reg:$v" 2>$null
        if($LASTEXITCODE -eq 0){$records.Add(($out -join "\n"))}
        elseif($LASTEXITCODE -eq 1){$records.Add('absent')}
        else{throw 'Existing input method state cannot be determined'}
    }}}
    $preload=(Get-ItemProperty -LiteralPath 'HKCU:\Keyboard Layout\Preload' -Name 1 -ErrorAction SilentlyContinue)
    $state=[ordered]@{identity=$records.ToArray(); default=@(Get-WinDefaultInputMethodOverride | Select-Object InputMethodTip);
        preload=if($null -ne $preload){$preload.'1'}else{$null}}
    $utf8=[Text.Encoding]::UTF8.GetBytes(($state | ConvertTo-Json -Depth 9 -Compress))
    [Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($utf8))
}
function Registrar([string]$Name,[switch]$WithDll) {
    $result=if($WithDll){& $exe $Name $dll 2>$null}else{& $exe $Name 2>$null}
    if($LASTEXITCODE -ne 0){throw "Registrar $Name failed ($LASTEXITCODE)"}
    return ($result -join "\n")
}
function Absent {
    $r=Registrar 'verify-absent'
    foreach($line in @('com_registered=false','tip_registered=false','profile_count=0','categories_registered_count=0')){
        if(-not $r.Contains($line)){throw "Absence not proven: $line"}
    }
}
function Attached-Windows {
    @(Get-Process -Name YimeTouchKeyboard -ErrorAction SilentlyContinue |
        Where-Object {$_.Path -ieq (Join-Path $root 'frontend\YimeTouchKeyboard.exe')})
}

function Remove-VerifiedPayloadFiles([string]$VerifiedRoot,[string]$VerifiedDll) {
    # Caller has already confirmed ownership, registry absence and inventory.
    # Keep this check here too before any recursive deletion.
    if((Resolve-Path -LiteralPath $VerifiedRoot).Path -cne $VerifiedRoot -or
       -not $VerifiedDll.StartsWith($VerifiedRoot+'\',[StringComparison]::OrdinalIgnoreCase)){
        throw 'Unexpected verified cleanup root or DLL path'
    }
    # A loaded DLL must not produce a half-cleaned package.
    try { Remove-Item -LiteralPath $VerifiedDll -Force }
    catch { [pscustomobject]@{status='unregistered-cleanup-pending'; reason=$_.Exception.Message}; return }
    Remove-Item -LiteralPath $VerifiedRoot -Recurse -Force
    if(Test-Path -LiteralPath $VerifiedRoot){throw 'Verified directory still present'}
    [pscustomobject]@{status='unregistered-and-removed'; existingInputMethodAndDefaultUnchanged=$true}
}

$package=(Resolve-Path -LiteralPath $PackageDirectory).Path
$source=Join-Path $package $identityName
$files=Read-Inventory (Join-Path $package 'payload-sha256.json')
Assert-File (Join-Path $source 'installed-18u-product.json') $files['installed-18u-product.json']
$descriptor=Get-Content -LiteralPath (Join-Path $source 'installed-18u-product.json') -Raw | ConvertFrom-Json
if($descriptor.sourceCommit -cne $release.Commit -or $descriptor.architecture -cne ('native-'+$release.Arch) -or
   $descriptor.product -cne 'yimecore-18u-cn55-acceptance' -or $descriptor.autostart -ne $false){throw 'Wrong acceptance descriptor'}
$exe=Join-Path $root "$($release.Arch)\$installerName"
$dll=Join-Path $root "$($release.Arch)\$dllName"
$stamp=Join-Path $root '.cn55-acceptance-receipt.json'

if($Operation -in @('Plan','Install')){
    foreach($rel in $files.Keys){Assert-File (Join-Path $source $rel) $files[$rel]}
}
if($Operation -eq 'Plan'){
    [pscustomobject]@{ status='verified-read-only'; device=$Device; architecture=$release.Arch; source=$release.Commit; files=$files.Count }
    return
}

if((!$hosted -and $env:COMPUTERNAME -ine $Device) -or [Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString() -cne $release.Os -or
   [Runtime.InteropServices.RuntimeInformation]::ProcessArchitecture.ToString() -cne $release.Os){
    throw 'Use the native shell on the designated machine'
}
$principal=[Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
if(-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)){throw 'Administrator approval required'}
if(-not $PSCmdlet.ShouldProcess("$Device / $root","CN55 $Operation")){return}
Assert-Protected (Split-Path -Parent $root)

if($Operation -eq 'Install'){
    if(Test-Path -LiteralPath $root){throw 'Dedicated directory already exists; never overwrite. Withdraw and finish cleanup first.'}
    $before=Get-Baseline
    New-Item -ItemType Directory -Path $root | Out-Null
    Assert-Protected $root
    foreach($rel in $files.Keys){
        $dest=Join-Path $root $rel
        [IO.Directory]::CreateDirectory((Split-Path -Parent $dest)) | Out-Null
        Assert-Protected (Split-Path -Parent $dest)
        [IO.File]::Copy((Join-Path $source $rel),$dest,$false)
        Assert-Protected $dest
        Assert-File $dest $files[$rel]
    }
    Absent
    $receipt=[ordered]@{ Device=$Device; Inventory=$release.Inventory; Baseline=$before }
    $j=[Text.UTF8Encoding]::new($false).GetBytes(($receipt | ConvertTo-Json -Compress))
    $stream=[IO.File]::Open($stamp,[IO.FileMode]::CreateNew,[IO.FileAccess]::Write,[IO.FileShare]::None)
    try{$stream.Write($j,0,$j.Length)}finally{$stream.Dispose()}
    Assert-Protected $stamp
    $null=Registrar 'register' -WithDll
    if((Registrar 'check-owned' -WithDll) -notmatch 'owned=true' -or (Get-Baseline) -cne $before){throw 'Registration postconditions not verified; retain evidence and withdraw before testing'}
    [pscustomobject]@{status='registered'; existingInputMethodAndDefaultUnchanged=$true}
    return
}

Assert-Protected $root
if((Resolve-Path -LiteralPath $root).Path -cne $root){throw 'Unexpected protected cleanup path'}
Assert-Protected $stamp
$receipt=Get-Content -LiteralPath $stamp -Raw | ConvertFrom-Json
if($receipt.Device -ine $Device -or $receipt.Inventory -cne $release.Inventory){throw 'Not this acceptance installation'}
foreach($a in @($exe,$dll)){
    Assert-Protected $a
    Assert-File $a $files[$a.Substring($root.Length+1).Replace('\','/')]
}
if(@(Attached-Windows).Count -gt 0){throw 'Close the acceptance keyboard itself first; other apps can remain open'}
if($Operation -eq 'Withdraw'){
    if((Registrar 'check-owned' -WithDll) -notmatch 'owned=true'){throw 'Ownership unknown'}
    $state=Registrar 'status'
    if($state -match 'tip_registered=true'){
        $r=Registrar 'unregister-tip' -WithDll
        if($r -notmatch 'tip_removal_complete=true' -or $r -notmatch 'com_retained=true'){throw 'TIP phase not verified'}
    }
    try { $null=Registrar 'unregister' -WithDll }
    catch {
        # Allow a fresh process to see the TIP removal after transient TSF
        # enumeration lag. Retry once, only with exact ownership and zero TIP.
        Start-Sleep -Seconds 3
        $state=Registrar 'status'
        if($state -notmatch 'tip_registered=false' -or $state -notmatch 'profile_count=0' -or
           $state -notmatch 'categories_registered_count=0' -or $state -notmatch 'com_registered=true' -or
           (Registrar 'check-owned' -WithDll) -notmatch 'owned=true'){throw}
        $null=Registrar 'unregister' -WithDll
    }
}
Absent
if((Get-Baseline) -cne $receipt.Baseline){throw 'Registration absent, but previous input method or default differs; files retained'}

$dirs=[Collections.Generic.HashSet[string]]::new([StringComparer]::OrdinalIgnoreCase)
foreach($rel in $files.Keys){
    $parent=Split-Path -Parent (Join-Path $root $rel)
    while($parent -ine $root){$null=$dirs.Add($parent);$parent=Split-Path -Parent $parent}
}
$members=@(Get-ChildItem -LiteralPath $root -Recurse -Force)
$knownFiles=@($members | Where-Object {-not $_.PSIsContainer})
if($knownFiles.Count -ne ($files.Count+1)){throw 'Unexpected file count; registered component is absent, files retained'}
foreach($item in $members){
    Assert-Protected $item.FullName
    if(-not $item.FullName.StartsWith($root+'\',[StringComparison]::OrdinalIgnoreCase)){throw 'Unexpected cleanup member'}
    if($item.PSIsContainer){if(-not $dirs.Contains($item.FullName)){throw 'Unknown directory; files retained'};continue}
    if($item.FullName -ieq $stamp){continue}
    $rel=$item.FullName.Substring($root.Length+1).Replace('\','/')
    if(-not $files.Contains($rel)){throw 'Unknown file; files retained'}
    Assert-File $item.FullName $files[$rel]
}
Remove-VerifiedPayloadFiles $root $dll
