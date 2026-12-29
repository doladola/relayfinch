#requires -Version 7.0
param(
    [Parameter(Mandatory)][ValidateRange(1,2147483647)][int]$Issue,
    [Parameter(Mandatory)][string]$Summary,
    [Parameter(Mandatory)][string]$Tests,
    [Parameter(Mandatory)][string]$Risk
)
. "$PSScriptRoot/issue-common.ps1"
$branch = Get-IssueBranch
if ((Invoke-Checked git branch --show-current) -cne $branch) { throw 'Wrong issue branch' }
Assert-CleanTree .
$title = Assert-OpenIssue
Invoke-Checked git fetch origin main
if (!(Invoke-Checked git log -1 --format=%H origin/main..HEAD)) { throw 'No commits' }
Invoke-Checked git diff --check origin/main...HEAD
function Get-OpenPr {
    $json = Invoke-Checked gh pr list --repo $repo --head $branch --base main --state open --json 'url,isCrossRepository'
    $items = $json | ConvertFrom-Json -NoEnumerate
    if ($items -isnot [array]) { throw 'Invalid PR list' }
    $found = @(foreach ($item in $items) {
        if ($item.isCrossRepository -isnot [bool] -or $item.url -isnot [string] -or !$item.url) {
            throw 'Invalid PR entry'
        }
        if (!$item.isCrossRepository) { $item }
    })
    if ($found.Count -gt 1) { throw 'Multiple open PRs for this branch' }
    if ($found.Count -eq 1) { return $found[0].url }
}
$existing = Get-OpenPr
$projectRoot = Split-Path -Parent $PSScriptRoot
$relative = if ($IsWindows) { '.venv/Scripts/python.exe' } else { '.venv/bin/python' }
$python = Join-Path $projectRoot $relative
$pythonFile = [IO.FileInfo]::new($python)
if (!$pythonFile.Exists -or $pythonFile.Length -le 0) {
    throw "Missing project Python at $relative. From the repository root run 'uv sync' (use 'uv sync --offline --no-python-downloads' only when Python 3.12.12 and the uv cache are already available; set UV_CACHE_DIR to a writable directory if needed)."
}
$plan = Invoke-Checked $python -I -B "$PSScriptRoot/version.py"
$body = "Closes #$Issue`n`n## 目标版本与发布范围`n$plan`n`n## 改动内容`n$Summary`n`n## 验证结果`n$Tests`n`n## 风险与兼容性`n$Risk"
Invoke-Checked git push -u origin "HEAD:refs/heads/$branch"
if ($existing) {
    Write-Output $existing
    return
}
try {
    $created = @(Invoke-Checked gh pr create --repo $repo --base main --head $branch --title "$title (#$Issue)" --body $body)
} catch {
    $existing = Get-OpenPr
    if (!$existing) { throw }
    Write-Output $existing
    return
}
if (!(($created -join '').Trim())) {
    $existing = Get-OpenPr
    if (!$existing) { throw 'PR creation returned no receipt and no open PR was found' }
    Write-Output $existing
    return
}
Write-Output $created
