# Synthetic temporary files only: no registrar, Program Files, Win32 focus, or user data.
$ErrorActionPreference='Stop'
$entry=Join-Path $PSScriptRoot 'cn55_acceptance_lifecycle.ps1'
$tokens=$errors=$null
$ast=[Management.Automation.Language.Parser]::ParseFile($entry,[ref]$tokens,[ref]$errors)
if($errors){throw ($errors | Out-String)}
$node=$ast.Find({param($a) $a -is [Management.Automation.Language.FunctionDefinitionAst] -and $a.Name -ceq 'Remove-VerifiedPayloadFiles'},$false)
if(-not $node){throw 'Cleanup function unavailable'}
. ([scriptblock]::Create($node.Extent.Text))
$temp=[IO.Path]::GetTempPath()
$root=Join-Path $temp ('yime-cn55-cleanup-test-'+[Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $root | Out-Null
$dll=Join-Path $root 'synthetic.dll'
$other=Join-Path $root 'receipt.txt'
[IO.File]::WriteAllText($dll,'synthetic, never load')
[IO.File]::WriteAllText($other,'keep until DLL can be removed')
try{
    $lock=[IO.File]::Open($dll,[IO.FileMode]::Open,[IO.FileAccess]::Read,[IO.FileShare]::Read)
    try {
        $r=Remove-VerifiedPayloadFiles $root $dll
        if($r.status -cne 'unregistered-cleanup-pending' -or -not (Test-Path -LiteralPath $dll) -or -not (Test-Path -LiteralPath $other)){
            throw 'A locked DLL must leave the whole fixture intact'
        }
    }finally{$lock.Dispose()}
    $r=Remove-VerifiedPayloadFiles $root $dll
    if($r.status -cne 'unregistered-and-removed' -or (Test-Path -LiteralPath $root)){throw 'Released fixture was not removed'}
    'PASS: locked DLL preserves full payload; release permits cleanup; no registry mutation'
}finally{
    if(Test-Path -LiteralPath $root){
        $checked=(Resolve-Path -LiteralPath $root).Path
        if($checked -ceq $root -and (Split-Path -Parent $checked) -ceq $temp.TrimEnd('\') -and
           (Split-Path -Leaf $checked) -match '^yime-cn55-cleanup-test-[a-f0-9]{32}$'){
            Remove-Item -LiteralPath $checked -Recurse -Force
        }
    }
}
