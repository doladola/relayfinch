param(
    [string]$ProjectPython
)

$ErrorActionPreference = 'Stop'
if (!$ProjectPython) {
    $ProjectPython = if ($IsWindows) { '.venv/Scripts/python.exe' } else { '.venv/bin/python' }
}

$declared = (Get-Content -Raw -LiteralPath .python-version).Trim()
if ($declared -notmatch '^\d+\.\d+\.\d+$') {
    throw "Invalid .python-version value: '$declared'"
}
Write-Output "Using .python-version: $declared"

& uv sync --frozen --python $declared
if ($LASTEXITCODE -ne 0) {
    throw "uv sync failed with exit code $LASTEXITCODE"
}

$check = @'
import os
import pathlib
import sys

declared = pathlib.Path(".python-version").read_text(encoding="utf-8").strip()
expected_version = tuple(int(part) for part in declared.split("."))
expected_python = os.path.normcase(os.path.abspath(sys.argv[1]))
actual_python = os.path.normcase(os.path.abspath(sys.executable))
expected_prefix = os.path.normcase(
    os.path.abspath(os.path.join(os.path.dirname(sys.argv[1]), ".."))
)
actual_prefix = os.path.normcase(os.path.abspath(sys.prefix))
print(f"sys.version_info[:3]={sys.version_info[:3]}")
print(f"sys.version={sys.version}")
print(f"sys.executable={sys.executable}")
print(f"sys.prefix={sys.prefix}")
assert sys.version_info[:3] == expected_version, f"Python version mismatch: declared {expected_version}, got {sys.version_info[:3]}"
assert actual_python == expected_python, f"Project interpreter mismatch: expected {expected_python}, got {actual_python}"
assert actual_prefix == expected_prefix, f"Project environment mismatch: expected {expected_prefix}, got {actual_prefix}"
'@
& $ProjectPython -I -B -c $check $ProjectPython
if ($LASTEXITCODE -ne 0) {
    throw "Project interpreter verification failed with exit code $LASTEXITCODE"
}
