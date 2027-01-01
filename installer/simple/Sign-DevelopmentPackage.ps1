# Make a new local development package from a verified, unsigned stage.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$PackageRoot,
    [Parameter(Mandatory)][string]$OutputRoot,
    [Parameter(Mandatory)][ValidatePattern('^[0-9a-fA-F]{40}$')][string]$Thumbprint
)
$ErrorActionPreference = 'Stop'
if ($env:YIME_RELEASE_SIGNING_REQUIRED -or $env:YIME_SIGN_CERT_SHA1 -or $env:CI) {
    throw 'Local development signing is disabled for CI and release signing.'
}
Import-Module (Join-Path $PSScriptRoot 'Product.psm1') -Force
$source = Read-Package (Resolve-Path -LiteralPath $PackageRoot).Path
if ($source.product.id -notin 'yimecore','yimecore-18u' -or $source.contract.target -ne 'windows-amd64') {
    throw 'Only local Windows amd64 YimeCore packages are supported.'
}
$out = Assert-PlainPath ($ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutputRoot))
if ((Test-Path -LiteralPath $out) -or $out.StartsWith($source.root+'\',[StringComparison]::OrdinalIgnoreCase)) {
    throw 'Choose a new output directory outside the package.'
}
$cert = Get-Item "Cert:\CurrentUser\My\$Thumbprint"
if ($cert.Subject -ne 'CN=Yime Local Development' -or $cert.Issuer -ne $cert.Subject -or
    !$cert.HasPrivateKey -or !$cert.Verify() -or !(Test-Path "Cert:\CurrentUser\Root\$Thumbprint") -or
    ($cert.Extensions | Where-Object { $_.Oid.Value -eq '2.5.29.37' }).EnhancedKeyUsages.Value -notcontains '1.3.6.1.5.5.7.3.3') {
    throw 'Expected a trusted current-user Yime development code signing certificate.'
}
$tool = Get-ChildItem 'C:\Program Files (x86)\Windows Kits\10\bin\*\x64\signtool.exe' |
    Sort-Object { [version]$_.Directory.Parent.Name } -Descending | Select-Object -First 1
if (!$tool) { throw 'Install the Windows SDK signing tools.' }

function Write-DevelopmentJson($Path,$Value) {
    [IO.File]::WriteAllText($Path,($Value | ConvertTo-Json -Depth 40),[Text.UTF8Encoding]::new($false))
}
# Never publish a partial package under the requested name.
$stage = $out + '.building-' + [guid]::NewGuid().ToString('N')
& (Join-Path $PSScriptRoot 'Build-Package.ps1') -Product $source.product.id -PayloadRoot (Join-Path $source.root 'payload') -OutputRoot $stage -Version ($source.manifest.version + '-devsigned') | Out-Null
$manifest = (Read-Package $stage).manifest
$root = Join-Path $stage 'payload'
$rows = @{}
foreach ($row in $manifest.files) { $rows[$row.path] = $row }
if ($rows.Count -ne $source.manifest.files.Count) { throw 'Package membership changed.' }
foreach ($original in $source.manifest.files) {
    if ($rows[$original.path].sha256 -cne $original.sha256) { throw "Changed input: $($original.path)" }
}
function Update-DevelopmentMember($Name) {
    $path = Join-Path $root $Name
    $rows[$Name].bytes = (Get-Item -LiteralPath $path).Length
    $rows[$Name].sha256 = Get-ContentHash $path
}
foreach ($row in $manifest.files) {
    if ($row.path -notmatch '\.(exe|dll)$') { continue }
    $file = Join-Path $root $row.path
    if ((Get-AuthenticodeSignature -LiteralPath $file).Status -ne 'NotSigned') { throw "Expected unsigned input: $file" }
    & $tool.FullName sign /sha1 $Thumbprint /fd SHA256 $file
    if ($LASTEXITCODE) { throw "Signing failed: $file" }
    $sig = Get-AuthenticodeSignature -LiteralPath $file
    if ($sig.Status -ne 'Valid' -or $sig.SignerCertificate.Thumbprint -ne $Thumbprint) { throw "Invalid signature: $file" }
    Update-DevelopmentMember $row.path
}
# Refresh nested hashes from the inside out before validating the whole package again.
if ($source.product.id -eq 'yimecore-18u') {
    if ($rows.ContainsKey('frontend/manifest.json')) {
        $path = Join-Path $root 'frontend/manifest.json'
        $front = Get-Content -LiteralPath $path -Raw -Encoding UTF8 | ConvertFrom-Json
        foreach ($entry in $front.files.PSObject.Properties) {
            $entry.Value = $rows['frontend/'+$entry.Name].sha256
        }
        Write-DevelopmentJson $path $front
        Update-DevelopmentMember 'frontend/manifest.json'
    }
    $path = Join-Path $root 'installed-18u-product.json'
    $descriptor = Get-Content -LiteralPath $path -Raw -Encoding UTF8 | ConvertFrom-Json
    foreach ($entry in $descriptor.files) {
        $entry.bytes = $rows[$entry.path].bytes
        $entry.sha256 = $rows[$entry.path].sha256
    }
    Write-DevelopmentJson $path $descriptor
    Update-DevelopmentMember 'installed-18u-product.json'
}
Write-DevelopmentJson (Join-Path $stage 'product-package.json') $manifest
$null = Read-Package $stage
[IO.Directory]::Move($stage,$out)
Write-Output "Development package ready: $out"
