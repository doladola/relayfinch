#requires -Version 7.0
$ErrorActionPreference = 'Stop'

$usageExit = 2
$missingExit = 127
$repoRoot = [IO.Path]::GetFullPath((Split-Path -Parent $PSScriptRoot))
$projectPythonRelative = if ($IsWindows) { '.venv/Scripts/python.exe' } else { '.venv/bin/python' }

function Test-UnderRoot([string]$Root, [string]$Path) {
    try {
        $rootFull = [IO.Path]::GetFullPath($Root).TrimEnd('\', '/')
        $pathFull = [IO.Path]::GetFullPath($Path).TrimEnd('\', '/')
        if ($pathFull.Equals($rootFull, [StringComparison]::OrdinalIgnoreCase)) { return $true }
        return $pathFull.StartsWith($rootFull + [IO.Path]::DirectorySeparatorChar, [StringComparison]::OrdinalIgnoreCase)
    } catch {
        return $true
    }
}

function Test-StoreAlias([string]$Path) {
    return $Path -match '(?i)(^|[\\/])Microsoft[\\/]WindowsApps([\\/]|$)'
}

function Resolve-PhysicalPath([string]$Path, [int]$Hops = 0) {
    if ($Hops -gt 40) { throw 'link loop' }
    $full = [IO.Path]::GetFullPath($Path)
    $root = [IO.Path]::GetPathRoot($full)
    $current = $root
    $parts = $full.Substring($root.Length).Split(
        [char[]]@([IO.Path]::DirectorySeparatorChar, [IO.Path]::AltDirectorySeparatorChar),
        [StringSplitOptions]::RemoveEmptyEntries)
    foreach ($part in $parts) {
        $next = [IO.Path]::Combine($current, $part)
        $item = Get-Item -LiteralPath $next -Force -ErrorAction Stop
        if (($item.Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0) {
            $target = @($item.Target | Where-Object { $_ })[0]
            if (!$target) { throw 'unresolved link' }
            $target = [string]$target
            if (![IO.Path]::IsPathFullyQualified($target)) {
                $target = [IO.Path]::Combine([IO.Path]::GetDirectoryName($next), $target)
            }
            $current = Resolve-PhysicalPath $target ($Hops + 1)
        } else {
            $current = $next
        }
    }
    return $current
}

function Resolve-UsableFile([string]$Path) {
    try {
        if ([string]::IsNullOrWhiteSpace($Path) -or ![IO.Path]::IsPathFullyQualified($Path)) { return $null }
        $full = [IO.Path]::GetFullPath($Path)
        if (![IO.File]::Exists($full) -or
            ![string]::Equals([IO.Path]::GetExtension($full), '.exe', [StringComparison]::OrdinalIgnoreCase)) {
            return $null
        }
        if ((Test-UnderRoot $repoRoot $full) -or (Test-StoreAlias $full)) { return $null }
        if ([IO.FileInfo]::new($full).Length -le 0) { return $null }
        $physical = [IO.Path]::GetFullPath((Resolve-PhysicalPath $full))
        if (![string]::Equals([IO.Path]::GetExtension($physical), '.exe', [StringComparison]::OrdinalIgnoreCase) -or
            (Test-UnderRoot $repoRoot $physical) -or (Test-StoreAlias $physical)) {
            return $null
        }
        return $physical
    } catch {
        return $null
    }
}

function Resolve-UsableDirectory([string]$Path) {
    try {
        if ([string]::IsNullOrWhiteSpace($Path) -or ![IO.Path]::IsPathFullyQualified($Path)) { return $null }
        $full = [IO.Path]::GetFullPath($Path)
        if (![IO.Directory]::Exists($full) -or (Test-UnderRoot $repoRoot $full)) { return $null }
        $physical = [IO.Path]::GetFullPath((Resolve-PhysicalPath $full))
        if (![IO.Directory]::Exists($physical) -or (Test-UnderRoot $repoRoot $physical)) { return $null }
        return $full
    } catch {
        return $null
    }
}

function Find-OnPath([string]$Name) {
    if ([string]::IsNullOrEmpty($env:PATH)) { return $null }
    $entries = $env:PATH.Split([char][IO.Path]::PathSeparator, [StringSplitOptions]::RemoveEmptyEntries)
    foreach ($entry in $entries) {
        $dir = $entry.Trim().Trim('"')
        if (!$dir -or ![IO.Path]::IsPathFullyQualified($dir)) { continue }
        try { $dir = [IO.Path]::GetFullPath($dir) } catch { continue }
        if (Test-UnderRoot $repoRoot $dir) { continue }
        $found = Resolve-UsableFile ([IO.Path]::Combine($dir, "$Name.exe"))
        if ($found) { return $found }
    }
    return $null
}

function Find-GoTool([string]$Name) {
    $found = Find-OnPath $Name
    if ($found) { return $found }
    if ($env:USERPROFILE -and [IO.Path]::IsPathFullyQualified($env:USERPROFILE)) {
        try {
            $candidate = [IO.Path]::Combine([string[]]@($env:USERPROFILE, '.relayfinch-dev', 'go', 'bin', "$Name.exe"))
            return Resolve-UsableFile $candidate
        } catch {
            return $null
        }
    }
    return $null
}

function Find-ProjectPython {
    try {
        $candidate = [IO.Path]::GetFullPath([IO.Path]::Combine($repoRoot, $projectPythonRelative))
        $file = [IO.FileInfo]::new($candidate)
        if (!$file.Exists -or $file.Length -le 0) { return $null }
        if ($IsWindows -and
            ![string]::Equals([IO.Path]::GetExtension($candidate), '.exe', [StringComparison]::OrdinalIgnoreCase)) {
            return $null
        }
        return $candidate
    } catch {
        return $null
    }
}

function Find-Uv {
    $found = Find-OnPath 'uv'
    if ($found) { return $found }
    if ($env:USERPROFILE -and [IO.Path]::IsPathFullyQualified($env:USERPROFILE)) {
        foreach ($relative in @('.local\bin\uv.exe', '.cargo\bin\uv.exe')) {
            try {
                $found = Resolve-UsableFile ([IO.Path]::Combine($env:USERPROFILE, $relative))
                if ($found) { return $found }
            } catch {
            }
        }
    }
    return $null
}

function Get-OfflineCache([string]$Current, [string]$Fallback) {
    $known = $null
    try {
        if ($Fallback -and [IO.Path]::IsPathFullyQualified($Fallback)) {
            $known = Resolve-UsableDirectory $Fallback
        }
    } catch {
        $known = $null
    }
    if ($Current -and [IO.Path]::IsPathFullyQualified($Current)) {
        try {
            $full = [IO.Path]::GetFullPath($Current)
            if (Resolve-UsableDirectory $full) { return @{ Action = 'keep' } }
        } catch {
        }
    }
    if ($known) { return @{ Action = 'set'; Value = $known } }
    if ($Current) { return @{ Action = 'remove' } }
    return @{ Action = 'keep' }
}

function Get-GoModuleCache {
    $fallback = $null
    try {
        if ($env:USERPROFILE -and [IO.Path]::IsPathFullyQualified($env:USERPROFILE)) {
            $candidate = [IO.Path]::Combine([string[]]@($env:USERPROFILE, '.relayfinch-dev', 'modules'))
            $fallback = Resolve-UsableDirectory $candidate
        }
    } catch {
        $fallback = $null
    }
    $current = $env:GOMODCACHE
    if ($current -and [IO.Path]::IsPathFullyQualified($current)) {
        try {
            if ([IO.Directory]::Exists([IO.Path]::GetFullPath($current))) {
                return @{ Action = 'keep' }
            }
        } catch {
        }
        if (!$fallback) { return @{ Action = 'keep' } }
    }
    if ($fallback) { return @{ Action = 'set'; Value = $fallback } }
    if ($current) { return @{ Action = 'remove' } }
    return @{ Action = 'keep' }
}

$allArgs = @($args)
$usage = @(
    'usage: ./scripts/worker-test.ps1 <go|gofmt|python|uv> [arguments...]',
    "  python uses only the project interpreter ($projectPythonRelative); create it with 'uv sync' (use 'uv sync --offline --no-python-downloads' only when Python 3.12.12 and the uv cache are already available)"
) -join [Environment]::NewLine
if ($allArgs.Count -eq 0) {
    [Console]::Error.WriteLine($usage)
    exit $usageExit
}
$toolName = ([string]$allArgs[0]).ToLowerInvariant()
if ($toolName -in @('help', '-h', '--help')) {
    [Console]::Out.WriteLine($usage)
    exit 0
}
$toolArgs = [string[]]@($allArgs | Select-Object -Skip 1)
$prefixArgs = @()
$executable = $null

switch ($toolName) {
    'go' { $executable = Find-GoTool 'go' }
    'gofmt' { $executable = Find-GoTool 'gofmt' }
    'python' {
        $executable = Find-ProjectPython
        $prefixArgs = @('-I', '-B')
    }
    'uv' { $executable = Find-Uv }
    default {
        [Console]::Error.WriteLine("worker-test: unsupported tool: $toolName")
        [Console]::Error.WriteLine($usage)
        exit $usageExit
    }
}

if (!$executable) {
    if ($toolName -eq 'python') {
        [Console]::Error.WriteLine("worker-test: missing project Python at $projectPythonRelative; run 'uv sync' from the repository root (use 'uv sync --offline --no-python-downloads' only when Python 3.12.12 and the uv cache are already available; set UV_CACHE_DIR to a writable directory if needed)")
    } else {
        [Console]::Error.WriteLine("worker-test: missing usable $toolName executable")
    }
    exit $missingExit
}

$psi = [System.Diagnostics.ProcessStartInfo]::new()
$psi.FileName = $executable
$psi.UseShellExecute = $false
foreach ($argument in $prefixArgs) { [void]$psi.ArgumentList.Add($argument) }
foreach ($argument in $toolArgs) { [void]$psi.ArgumentList.Add($argument) }

if ($toolName -eq 'go' -or $toolName -eq 'gofmt') {
    # Go also writes telemetry under APPDATA, independently of GOENV.
    $psi.Environment['APPDATA'] = [IO.Path]::Combine([IO.Path]::GetTempPath(), 'relayfinch-go-' + [guid]::NewGuid().ToString('N'))
    $psi.Environment['GOPROXY'] = 'off'
    $psi.Environment['GOTOOLCHAIN'] = 'local'
    $psi.Environment['GONOPROXY'] = 'none'
    $psi.Environment['GOENV'] = 'off'
    $psi.Environment['GOWORK'] = 'off'
    $cache = Get-GoModuleCache
    switch ($cache.Action) {
        'set' { $psi.Environment['GOMODCACHE'] = [string]$cache.Value }
        'remove' { [void]$psi.Environment.Remove('GOMODCACHE') }
    }
}

if ($toolName -eq 'uv') {
    $psi.Environment['UV_NO_CONFIG'] = '1'
    $psi.Environment['UV_OFFLINE'] = '1'
    $psi.Environment['UV_PYTHON_DOWNLOADS'] = 'never'
    $uvCache = ''
    if ($env:USERPROFILE -and [IO.Path]::IsPathFullyQualified($env:USERPROFILE)) {
        $uvCache = [IO.Path]::Combine([string[]]@($env:USERPROFILE, '.relayfinch-dev', 'uv-cache'))
    }
    $cache = Get-OfflineCache $env:UV_CACHE_DIR $uvCache
    switch ($cache.Action) {
        'set' { $psi.Environment['UV_CACHE_DIR'] = [string]$cache.Value }
        'remove' { [void]$psi.Environment.Remove('UV_CACHE_DIR') }
    }
    $uvPython = ''
    if ($env:APPDATA -and [IO.Path]::IsPathFullyQualified($env:APPDATA)) {
        $uvPython = [IO.Path]::Combine([string[]]@($env:APPDATA, 'uv', 'python'))
    }
    $pythonDir = Get-OfflineCache $env:UV_PYTHON_INSTALL_DIR $uvPython
    switch ($pythonDir.Action) {
        'set' { $psi.Environment['UV_PYTHON_INSTALL_DIR'] = [string]$pythonDir.Value }
        'remove' { [void]$psi.Environment.Remove('UV_PYTHON_INSTALL_DIR') }
    }
}

try {
    $process = [System.Diagnostics.Process]::Start($psi)
    if ($null -eq $process) { throw 'process did not start' }
} catch {
    [Console]::Error.WriteLine("worker-test: unable to start ${toolName}: $($_.Exception.Message)")
    exit $missingExit
}

$process.WaitForExit()
$exitCode = $process.ExitCode
$process.Dispose()
exit $exitCode
