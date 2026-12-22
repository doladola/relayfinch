#requires -Version 7.0
param(
    [Parameter(Mandatory)][ValidateRange(1,2147483647)][int]$Issue,
    [ValidateSet('feat','fix','refactor')][string]$Type = 'feat',
    [ValidatePattern('^[a-z0-9]+(-[a-z0-9]+)*$')][string]$Slug = 'issue'
)
. "$PSScriptRoot/issue-common.ps1"
$title = Assert-OpenIssue
$branch = "$Type/$Issue-$Slug".ToLowerInvariant()
if (Invoke-Checked git branch --list "*/$Issue-*") {
    $existing = Get-IssueBranch
    if (($PSBoundParameters.ContainsKey('Type') -and !$existing.StartsWith("$Type/".ToLowerInvariant())) -or
        ($PSBoundParameters.ContainsKey('Slug') -and !$existing.EndsWith("/$Issue-$Slug".ToLowerInvariant()))) {
        throw 'Existing branch differs from requested type or slug'
    }
    $existingTree = Get-IssueTree $existing
    Write-Output "#$Issue $title ($existing)"
    Write-Output $existingTree
    return
}
$parent = Split-Path $tree
if (Test-Path -LiteralPath $parent) { Assert-TreePath $parent }
Invoke-Checked git fetch origin '+refs/heads/*:refs/remotes/origin/*'
if ((Test-Path -LiteralPath $tree) -or
    (Invoke-Checked git branch --list "*/$Issue-*") -or
    (Invoke-Checked git ls-remote --heads origin "refs/heads/*/$Issue-*")) {
    throw "Existing worktree or branch for #$Issue. Check git worktree list."
}
Invoke-Checked git worktree add --no-track -b $branch $tree origin/main
Write-Output "#$Issue $title"
Write-Output $tree
