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
$existing = Invoke-Checked gh pr list --repo $repo --head $branch --base main --state open --json url,isCrossRepository | ConvertFrom-Json |
    Where-Object { !$_.isCrossRepository }
$plan = Invoke-Checked python -I "$PSScriptRoot/version.py"
$body = "Closes #$Issue`n`n## 目标版本与发布范围`n$plan`n`n## 改动内容`n$Summary`n`n## 验证结果`n$Tests`n`n## 风险与兼容性`n$Risk"
Invoke-Checked git push -u origin "HEAD:refs/heads/$branch"
if ($existing) {
    Write-Output $existing.url
    return
}
Invoke-Checked gh pr create --repo $repo --base main --head $branch --title "$title (#$Issue)" --body $body
