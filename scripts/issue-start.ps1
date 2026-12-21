#requires -Version 7.0
param(
    [Parameter(Mandatory)][ValidateRange(1,2147483647)][int]$Issue,
    [ValidateSet('feat','fix','refactor')][string]$Type = 'feat',
    [ValidatePattern('^[a-z0-9]+(-[a-z0-9]+)*$')][string]$Slug = 'issue'
)
. "$PSScriptRoot/issue-common.ps1"
$title = Assert-OpenIssue
Invoke-Checked git fetch origin '+refs/heads/*:refs/remotes/origin/*'
if ((Test-Path -LiteralPath $tree) -or
    (Invoke-Checked git branch --list "*/$Issue-*") -or
    (Invoke-Checked git ls-remote --heads origin "refs/heads/*/$Issue-*")) {
    throw "Existing worktree or branch for #$Issue. Check git worktree list."
}
$branch = "$Type/$Issue-$Slug".ToLowerInvariant()
Invoke-Checked git worktree add --no-track -b $branch $tree origin/main
Write-Output "#$Issue $title"
Write-Output $tree
