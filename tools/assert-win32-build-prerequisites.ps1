param(
    [string]$RepoRoot = (Split-Path -Parent $PSScriptRoot),
    [switch]$RequireToolchain,
    [switch]$RequireBuildArtifacts
)

$ErrorActionPreference = 'Stop'
$repoRoot = (Resolve-Path -LiteralPath $RepoRoot).Path
$toolchain = '1.97.0-i686-pc-windows-msvc'

$cmakeText = Get-Content -LiteralPath (Join-Path $repoRoot 'CMakeLists.txt') -Raw
if ($cmakeText -notmatch ('set\(Rust_TOOLCHAIN\s+"{0}"' -f [regex]::Escape($toolchain))) {
    throw "CMake must pin Rust_TOOLCHAIN to $toolchain."
}
if ($cmakeText -match '(?m)^\s*(include\(FetchContent\)|FetchContent_)' -or
    $cmakeText -notmatch 'add_subdirectory\([^\r\n]*third_party/corrosion') {
    throw 'CMake must use the vendored Corrosion source and must not fetch it from the network.'
}
$cargoConfig = Get-Content -LiteralPath (Join-Path $repoRoot 'PIMELauncher\.cargo\config.toml') -Raw
if ($cargoConfig -notmatch 'target\s*=\s*"i686-pc-windows-msvc"') {
    throw 'PIMELauncher/.cargo/config.toml must target i686-pc-windows-msvc.'
}
if ($cargoConfig -notmatch 'rustflags\s*=\s*\[[^\]]*"target-feature=\+crt-static"') {
    throw 'PIMELauncher must statically link its Win32 CRT for a self-contained package.'
}
if ($cargoConfig -notmatch 'offline\s*=\s*true' -or
    $cargoConfig -notmatch 'replace-with\s*=\s*"vendored-sources"' -or
    $cargoConfig -notmatch 'directory\s*=\s*"vendor"') {
    throw 'PIMELauncher Cargo must resolve the locked vendored crates in offline mode.'
}
$rootCargoConfig = Get-Content -LiteralPath (Join-Path $repoRoot '.cargo\config.toml') -Raw
if ($rootCargoConfig -notmatch 'offline\s*=\s*true' -or
    $rootCargoConfig -notmatch 'replace-with\s*=\s*"vendored-sources"' -or
    $rootCargoConfig -notmatch 'directory\s*=\s*"PIMELauncher/vendor"') {
    throw 'Root Cargo configuration must make CMake/Corrosion use vendored crates offline.'
}
foreach ($requiredVendorPath in @(
    'third_party\corrosion\CMakeLists.txt',
    'third_party\corrosion\LICENSE',
    'PIMELauncher\vendor'
)) {
    if (-not (Test-Path -LiteralPath (Join-Path $repoRoot $requiredVendorPath))) {
        throw "Required vendored build dependency is missing: $requiredVendorPath"
    }
}

if ($RequireToolchain) {
    $rustupCommand = Get-Command rustup.exe -ErrorAction SilentlyContinue
    $rustupPath = if ($rustupCommand) { $rustupCommand.Source } else { $null }
    if (-not $rustupPath) {
        $directRustup = Join-Path $env:USERPROFILE '.cargo\bin\rustup.exe'
        if (Test-Path -LiteralPath $directRustup) { $rustupPath = $directRustup }
    }
    if (-not $rustupPath) {
        throw 'rustup.exe was not found. Check %USERPROFILE%\.cargo\bin before reinstalling Rust.'
    }
    $toolchains = @(& $rustupPath toolchain list)
    if ($LASTEXITCODE -ne 0 -or -not ($toolchains -match ('^{0}(?:\s|$)' -f [regex]::Escape($toolchain)))) {
        throw "Pinned i686 host toolchain is missing. Run: rustup toolchain install $toolchain --profile minimal"
    }
    $versionInfo = @(& $rustupPath run $toolchain rustc -vV)
    if ($LASTEXITCODE -ne 0 -or $versionInfo -cnotcontains 'host: i686-pc-windows-msvc' -or
        $versionInfo -cnotcontains 'release: 1.97.0') {
        throw "Expected Rust $toolchain. Got: $($versionInfo -join ', ')"
    }
    & $rustupPath run $toolchain cargo --version
    if ($LASTEXITCODE -ne 0) { throw 'Pinned i686 host cargo could not run.' }
}

if ($RequireBuildArtifacts) {
    $required = @(
        'build\PIMELauncher\PIMELauncher.exe',
        'build\PIMETextService\Release\PIMETextService.dll',
        'build64\PIMETextService\Release\PIMETextService.dll',
        'go-backend\build\go-backend\server.exe'
    )
    $missing = @($required | Where-Object { -not (Test-Path -LiteralPath (Join-Path $repoRoot $_) -PathType Leaf) })
    if ($missing.Count -gt 0) {
        throw "Required developer-install artifacts are missing: $($missing -join ', '). Rebuild with build.bat; do not weaken dev-install assertions."
    }
}

Write-Host 'Win32 build prerequisites passed.'
