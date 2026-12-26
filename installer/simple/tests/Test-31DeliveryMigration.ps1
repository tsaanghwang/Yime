# Exercise the real read-only check on private fixtures, never the setup entry point.
$ErrorActionPreference='Stop'
Set-StrictMode -Version 2.0
Import-Module (Join-Path $PSScriptRoot '../Product.psm1') -Force -DisableNameChecking
$tokens=$null;$errors=$null
$ast=[Management.Automation.Language.Parser]::ParseFile((Join-Path $PSScriptRoot '../Setup.ps1'),[ref]$tokens,[ref]$errors)
if($errors.Count){throw $errors[0]}
$fn=$ast.Find({param($n) $n -is [Management.Automation.Language.FunctionDefinitionAst] -and $n.Name -eq 'Open-DeliveryMigrationGuard'},$true)
if(-not $fn){throw 'No migration check'}
. ([scriptblock]::Create($fn.Extent.Text))
$policy=$ast.Find({param($n) $n -is [Management.Automation.Language.FunctionDefinitionAst] -and $n.Name -eq 'Test-DeliveryMaintenance'},$true)
. ([scriptblock]::Create($policy.Extent.Text))
foreach($operation in @('Install','Uninstall')){
    if(-not (Test-DeliveryMaintenance 'yimecore-18u' $operation)){throw "Missing guard for $operation"}
    if(Test-DeliveryMaintenance 'rime-pime' $operation){throw 'Unrelated product affected'}
}
if(Test-DeliveryMaintenance 'yimecore-18u' 'Check'){throw 'Check must be non-mutating'}
if($ast.Extent.Text -notmatch 'if\(Test-DeliveryMaintenance \$product\.id \$Action\)\{' -or
    $ast.Extent.Text -notmatch '-ReserveOwner:\$administrator'){throw 'Maintenance entry is not protected'}
$dir=Join-Path ([IO.Path]::GetTempPath()) ('YimeMigrationFixture-'+[guid]::NewGuid().ToString('N'))
function Assert-MigrationCase([bool]$Allow) {
    $result=$null
    try{$result=Open-DeliveryMigrationGuard $dir}
    catch{if($Allow){throw};return}
    try{if(-not $Allow){throw ("Unexpected migration approval at line "+$MyInvocation.ScriptLineNumber)}}
    finally{foreach($item in $result.Handles){$item.Dispose()}}
}
Assert-MigrationCase $true
if(Test-Path -LiteralPath $dir){throw 'Created missing record path'}
$null=[IO.Directory]::CreateDirectory($dir)
$owner=Join-Path $dir 'touch-running.v2'
$rec=Join-Path $dir 'touch-delivery.v1'
try{
    $lease=Open-DeliveryMigrationGuard $dir -ReserveOwner
    try{Assert-MigrationCase $false}finally{foreach($h in $lease.Handles){$h.Dispose()}}
    if((Test-Path -LiteralPath $owner) -or (Test-Path -LiteralPath $rec)){throw 'Left state on clean first install'}
    $handle=[IO.File]::Create($owner)
    try{Assert-MigrationCase $false}finally{$handle.Dispose()}
    Assert-MigrationCase $true
    foreach($label in @('YIME2-P','YIME1-D','YIME1-C','YIME3-P','YIME3-C','bad','')){
        [IO.File]::WriteAllBytes($rec,[Text.Encoding]::ASCII.GetBytes($label))
        Assert-MigrationCase ($label -ceq 'YIME1-C')
        if([IO.File]::ReadAllText($rec) -cne $label){throw 'Modified record'}
    }
    $slot=[byte[]]::new(79)
    [Text.Encoding]::ASCII.GetBytes('YIME3-C').CopyTo($slot,0)
    $hash=[Security.Cryptography.SHA256]::Create()
    try{$hash.ComputeHash($slot,0,47).CopyTo($slot,47)}finally{$hash.Dispose()}
    [IO.File]::WriteAllBytes($rec,$slot)
    Assert-MigrationCase $true
    $busy=[IO.File]::Open($rec,[IO.FileMode]::Open,[IO.FileAccess]::ReadWrite,[IO.FileShare]::None)
    try{Assert-MigrationCase $false}finally{$busy.Dispose()}
    $lease=Open-DeliveryMigrationGuard $dir -ReserveOwner
    try{Assert-MigrationCase $false}finally{foreach($h in $lease.Handles){$h.Dispose()}}
    if(-not (Test-Path -LiteralPath $owner)){throw 'Existing owner removed'}
    $pending=[byte[]]$slot.Clone()
    [Text.Encoding]::ASCII.GetBytes('YIME3-P').CopyTo($pending,0)
    foreach($i in @(7,23,31,39,43)){$pending[$i]=1}
    $sha=[Security.Cryptography.SHA256]::Create()
    try{$sha.ComputeHash($pending,0,47).CopyTo($pending,47)}finally{$sha.Dispose()}
    [IO.File]::WriteAllBytes($rec,$pending)
    Assert-MigrationCase $false
    if([Convert]::ToBase64String([IO.File]::ReadAllBytes($rec)) -cne [Convert]::ToBase64String($pending)){throw 'Changed pending record'}
    [Text.Encoding]::ASCII.GetBytes('YIME3-R').CopyTo($pending,0)
    $sha=[Security.Cryptography.SHA256]::Create()
    try{$sha.ComputeHash($pending,0,47).CopyTo($pending,47)}finally{$sha.Dispose()}
    [IO.File]::WriteAllBytes($rec,$pending)
    Assert-MigrationCase $false
    if([Convert]::ToBase64String([IO.File]::ReadAllBytes($rec)) -cne [Convert]::ToBase64String($pending)){throw 'Changed release obligation'}
    foreach($case in @('YIME4-P','YIME4-R','YIME4-C','bad-checksum','no-endpoint')){
        $bound=[byte[]]::new(111)
        $label=if($case.StartsWith('YIME4-')){$case}else{'YIME4-P'}
        [Text.Encoding]::ASCII.GetBytes($label).CopyTo($bound,0)
        foreach($i in @(7,23,31,39,43,47)){$bound[$i]=1}
        if($case -eq 'no-endpoint'){$bound[47]=0}
        $sha=[Security.Cryptography.SHA256]::Create()
        try{$sha.ComputeHash($bound,0,79).CopyTo($bound,79)}finally{$sha.Dispose()}
        if($case -eq 'bad-checksum'){$bound[110]=$bound[110] -bxor 1}
        [IO.File]::WriteAllBytes($rec,$bound)
        $reason=switch($case){
            'YIME4-P' {'R2 pending operation.*'}
            'YIME4-R' {'R2 settled, release pending.*'}
            default {'Invalid R2 delivery record.*'}
        }
        foreach($reserve in @($false,$true)){
            $blocked=$false
            $guard=$null
            try{$guard=Open-DeliveryMigrationGuard $dir -ReserveOwner:$reserve}
            catch{
                if($_.Exception.Message -cnotlike $reason){throw}
                $blocked=$true
            }
            finally{if($null -ne $guard){foreach($h in $guard.Handles){$h.Dispose()}}}
            if(-not $blocked){throw "Unexpected R2 maintenance approval: $case"}
            if([Convert]::ToBase64String([IO.File]::ReadAllBytes($rec)) -cne [Convert]::ToBase64String($bound)){
                throw "R2 record changed: $case"
            }
        }
    }
    $slot[78]=$slot[78] -bxor 1
    [IO.File]::WriteAllBytes($rec,$slot)
    Assert-MigrationCase $false
    'PASS read-only migration: absent, active, idle, pending, settled, corrupt, legacy records preserved'
}finally{
    foreach($file in @($owner,$rec)){if(Test-Path -LiteralPath $file){Remove-Item -LiteralPath $file}}
    [IO.Directory]::Delete($dir,$false)
}
