# Disposable hosted Windows runner only. The lifecycle and registrar enforce
# the same exact runner/repository/ref and target path independently.
$ErrorActionPreference='Stop'
if($env:GITHUB_ACTIONS -cne 'true' -or $env:RUNNER_ENVIRONMENT -cne 'github-hosted' -or
   $env:GITHUB_REPOSITORY -cne 'tsaanghwang/Yime' -or $env:GITHUB_REF -cne 'refs/heads/validation/cn55-registration-20261214'){
    throw 'This is a hosted-only lifecycle test'
}
$entry=Join-Path $PSScriptRoot 'cn55_acceptance_lifecycle.ps1'
$package=Join-Path $env:RUNNER_TEMP 'cn55-lifecycle-input'
$root=Join-Path $env:RUNNER_TEMP 'YimeCore 18u CN55 Acceptance'
$dll=Join-Path $root 'x64/YimeTextService18u.dll'
$anchor=(Get-FileHash -LiteralPath (Join-Path $package 'payload-sha256.json')).Hash
$shared=@{Device='HostedWindows'; PackageDirectory=$package; HostedInventorySha256=$anchor; Confirm=$false}
$p=& $entry @shared -Operation Plan
if($p.status -cne 'verified-read-only' -or (Test-Path -LiteralPath $root)){throw 'Plan was not read-only'}
try {
    $installed=& $entry @shared -Operation Install
    if($installed.status -cne 'registered' -or $installed.existingInputMethodAndDefaultUnchanged -ne $true){throw 'Lifecycle install not attested'}
    $refused=$false
    try {$null=& $entry @shared -Operation Install} catch {
        if($_.Exception.Message -notlike '*never overwrite*'){throw}
        $refused=$true
    }
    if(!$refused){throw 'Installed payload overwrite was not refused'}
    Write-Output 'PASS lifecycle: install and overwrite refusal'
    $filesBefore=@(Get-ChildItem -LiteralPath $root -Recurse -Force -File).Count
    if($filesBefore -ne 43){throw 'Unexpected installed files including receipt'}
    $lock=[IO.File]::Open($dll,[IO.FileMode]::Open,[IO.FileAccess]::Read,[IO.FileShare]::Read)
    try {
        $withdraw=& $entry @shared -Operation Withdraw
        $filesAfter=@(Get-ChildItem -LiteralPath $root -Recurse -Force -File).Count
        if($withdraw.status -cne 'unregistered-cleanup-pending' -or $filesAfter -ne $filesBefore){
            throw 'Withdraw under DLL lock must remove registration but preserve the complete payload'
        }
        $u=& (Join-Path $root 'x64/Yime18uProductRegistration.exe') verify-absent
        if($LASTEXITCODE -ne 0 -or ($u -join ' ') -notmatch 'com_registered=false.*tip_registered=false'){throw 'Temporary registration remains'}
        Write-Output 'PASS lifecycle: locked DLL retained complete payload; TIP and COM absent'
    } finally { $lock.Dispose() }
    $clean=& $entry @shared -Operation Cleanup
    if($clean.status -cne 'unregistered-and-removed' -or $clean.existingInputMethodAndDefaultUnchanged -ne $true -or
       (Test-Path -LiteralPath $root)){throw 'Cleanup not attested'}
    Write-Output 'PASS lifecycle: released files removed; existing profile and default unchanged'
} finally {
    # Preserve original test failure. Try only the owned reversible path if a
    # previous step failed, never a forced registry or directory deletion.
    if(Test-Path -LiteralPath (Join-Path $root '.cn55-acceptance-receipt.json')){
        try {$null=& $entry @shared -Operation Cleanup}
        catch {
            try {$null=& $entry @shared -Operation Withdraw}
            catch {
                Write-Warning ('Unified teardown did not complete: '+$_.Exception.Message)
                # Last-resort VM-only cleanup uses the already guarded registrar,
                # never manual registry/file deletion. Preserve the failed result.
                $tool=Join-Path $root 'x64/Yime18uProductRegistration.exe'
                if(Test-Path -LiteralPath $tool){
                    $owner=& $tool check-owned $dll 2>$null
                    if($LASTEXITCODE -eq 0 -and ($owner -join ' ') -match 'owned=true'){
                        $null=& $tool unregister-tip $dll 2>$null
                        if($LASTEXITCODE -eq 0){$null=& $tool unregister $dll 2>$null}
                        $null=& $tool verify-absent 2>$null
                        if($LASTEXITCODE -eq 0){Write-Output 'Fallback verified registration absent; unified test remains failed'}
                    }
                }
            }
        }
    }
}
