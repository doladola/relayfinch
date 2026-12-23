#requires -Version 7.0
[CmdletBinding(SupportsShouldProcess)]
param([Parameter(Mandatory)][ValidateRange(1,2147483647)][int]$Issue)
. "$PSScriptRoot/issue-common.ps1"
$branch = Get-IssueBranch
function Get-CleanupTip {
    if ((Get-IssueBranch) -cne $branch -or
        [IO.Path]::GetFullPath((Get-IssueTree $branch)) -cne [IO.Path]::GetFullPath($tree)) {
        throw 'Refusing to remove a custom worktree or changed branch'
    }
    Assert-CleanTree $tree
    if (Invoke-Checked git -C $tree ls-files --others --ignored --exclude-standard) {
        throw 'Review ignored files before removing this worktree'
    }
    if (Invoke-Checked git -C $tree ls-files -v | Where-Object { $_ -cmatch '^[a-zS] ' }) {
        throw 'Review assume-unchanged or skip-worktree files before removal'
    }
    Invoke-Checked git -C $tree rev-parse HEAD
}
$tip = Get-CleanupTip
$record = Invoke-Checked gh api "repos/$repo/issues/$Issue" | ConvertFrom-Json
if ($record.pull_request -or $record.state -cne 'closed') { throw 'Expected a closed issue' }
$merged = Invoke-Checked gh pr list --repo $repo --head $branch --base main --state merged --json 'headRefName,headRefOid,isCrossRepository' | ConvertFrom-Json
if (!($merged | Where-Object { $_.isCrossRepository -is [bool] -and !$_.isCrossRepository -and
            $_.headRefName -ceq $branch -and $_.headRefOid -ceq $tip })) {
    throw 'No merged PR for this exact commit'
}
if ($PSCmdlet.ShouldProcess("$tree ($branch)", 'Remove worktree and local branch')) {
    # Network requests and interactive confirmation can leave time for local edits.
    if ((Get-CleanupTip) -cne $tip) { throw 'Worktree commit changed during cleanup' }
    Invoke-Checked git worktree remove $tree
    if ((Invoke-Checked git rev-parse "refs/heads/$branch") -cne $tip) { throw 'Branch tip changed' }
    Invoke-Checked git branch -d -- $branch
}
