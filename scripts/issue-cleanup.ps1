#requires -Version 7.0
[CmdletBinding(SupportsShouldProcess)]
param([Parameter(Mandatory)][ValidateRange(1,2147483647)][int]$Issue)
. "$PSScriptRoot/issue-common.ps1"
$branch = Get-IssueBranch
if ([IO.Path]::GetFullPath((Get-IssueTree $branch)) -cne [IO.Path]::GetFullPath($tree)) {
    throw 'Refusing to remove a custom worktree'
}
Assert-CleanTree $tree
if (Invoke-Checked git -C $tree ls-files --others --ignored --exclude-standard) {
    throw 'Review ignored files before removing this worktree'
}
$tip = Invoke-Checked git -C $tree rev-parse HEAD
$merged = Invoke-Checked gh pr list --repo $repo --head $branch --base main --state merged --json headRefOid,isCrossRepository | ConvertFrom-Json
if (!($merged | Where-Object { !$_.isCrossRepository -and $_.headRefOid -eq $tip })) {
    throw 'No merged PR for this exact commit'
}
if ($PSCmdlet.ShouldProcess("$tree ($branch)", 'Remove worktree and local branch')) {
    Invoke-Checked git worktree remove $tree
    Invoke-Checked git branch -d -- $branch
}
