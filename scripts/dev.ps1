#requires -Version 7.0
param([Parameter(Mandatory)][ValidateSet('setup','status','doctor','preflight','resume','metrics')][string]$Action,
      [Parameter(ValueFromRemainingArguments)][string[]]$Options)
$ErrorActionPreference = 'Stop'
$repoRoot = Split-Path -Parent $PSScriptRoot
$relative = if ($IsWindows) { '.venv/Scripts/python.exe' } else { '.venv/bin/python' }
$python = [IO.Path]::GetFullPath([IO.Path]::Combine($repoRoot, $relative))
$usable = $false
try {
    $file = [IO.FileInfo]::new($python)
    if ($file.Exists -and $file.Length -gt 0) {
        $usable = !$IsWindows -or
            [string]::Equals([IO.Path]::GetExtension($python), '.exe', [StringComparison]::OrdinalIgnoreCase)
    }
} catch {
    $usable = $false
}
if (!$usable) {
    [Console]::Error.WriteLine("dev: missing project Python at $relative; run 'uv sync' from the repository root (use 'uv sync --offline --no-python-downloads' only when Python 3.12.12 and the uv cache are already available; set UV_CACHE_DIR to a writable directory if needed)")
    exit 127
}
$entry = Join-Path $PSScriptRoot 'dev.py'
& $python -I -B $entry $Action.ToLowerInvariant() @Options
exit $LASTEXITCODE
