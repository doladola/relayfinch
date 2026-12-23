#requires -Version 7.0
param([Parameter(Mandatory)][ValidateSet('setup','status','doctor','preflight','resume','metrics')][string]$Action,
      [Parameter(ValueFromRemainingArguments)][string[]]$Options)
$ErrorActionPreference = 'Stop'
$entry = Join-Path $PSScriptRoot 'dev.py'
$python = Get-Command python -CommandType Application -ErrorAction SilentlyContinue |
    Where-Object Source -NotLike '*\Microsoft\WindowsApps\*' | Select-Object -First 1
if ($python) {
    & $python.Source -I $entry $Action.ToLowerInvariant() @Options
} elseif (Get-Command uv -CommandType Application -ErrorAction SilentlyContinue) {
    $interpreter = uv python find --offline --no-python-downloads 3.12
    if ($LASTEXITCODE) { throw 'Install Python 3.12 or use python3 -I scripts/dev.py' }
    & $interpreter -I $entry $Action.ToLowerInvariant() @Options
} else {
    throw 'Install Python 3.12 or use python3 -I scripts/dev.py'
}
exit $LASTEXITCODE
