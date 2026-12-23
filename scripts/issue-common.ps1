$ErrorActionPreference = 'Stop'
function Invoke-Checked {
    $program, $parameters = $args
    & $program @parameters
    if ($LASTEXITCODE -ne 0) { throw "$program failed ($LASTEXITCODE)" }
}

function Get-IssueBranch {
    $branches = @(Invoke-Checked git branch --format='%(refname:short)' --list "feat/$Issue-*" "fix/$Issue-*" "refactor/$Issue-*")
    if ($branches.Count -ne 1 -or $branches[0] -cnotmatch "^(feat|fix|refactor)/$Issue-[a-z0-9]+(-[a-z0-9]+)*$") {
        throw "Expected one local branch for #$Issue"
    }
    $branches[0]
}

function Assert-TreePath($path) {
    foreach ($item in @((Split-Path $path), $path)) {
        if ([IO.File]::GetAttributes($item) -band [IO.FileAttributes]::ReparsePoint) {
            throw "Redirected worktree path: $item"
        }
    }
}

function Get-IssueTree($branch) {
    # %(worktreepath) only reports one path even for multiple checkouts.
    $entries = @(Invoke-Checked git worktree list --porcelain)
    if (@($entries -ceq "branch refs/heads/$branch").Count -ne 1) {
        throw 'Expected exactly one checkout of the issue branch'
    }
    $path = Invoke-Checked git -c core.quotePath=false branch --format='%(worktreepath)' --list $branch
    if (!$path -or $path -eq $mainTree) { throw 'Expected a linked worktree' }
    Assert-TreePath $path
    $common = Invoke-Checked git rev-parse --path-format=absolute --git-common-dir
    if ((Invoke-Checked git -C $path rev-parse --path-format=absolute --git-common-dir) -cne $common -or
        (Invoke-Checked git -C $path rev-parse --show-toplevel) -cne $path -or
        (Invoke-Checked git -C $path branch --show-current) -cne $branch) {
        throw 'Wrong worktree'
    }
    $path
}

function Assert-OpenIssue {
    $record = Invoke-Checked gh api "repos/$repo/issues/$Issue" | ConvertFrom-Json
    if ($record.pull_request -or $record.state -ne 'open') { throw "Expected open issue #$Issue" }
    $record.title
}

function Assert-CleanTree($path) {
    if (Invoke-Checked git -C $path status --porcelain --untracked-files=all) {
        throw "Uncommitted changes in $path"
    }
}

$remote = Invoke-Checked git remote get-url origin
if ($remote -notmatch '^(?:git@github\.com:|https://github\.com/)([\w.-]+/[\w.-]+?)(?:\.git)?$') {
    throw 'Expected a GitHub origin'
}
$repo = $Matches[1]
if ((Invoke-Checked git remote get-url --push --all origin) -cne $remote) {
    throw 'Check origin push URLs'
}
$mainTree = ((Invoke-Checked git -c core.quotePath=false worktree list --porcelain)[0] -replace '^worktree ', '')
$clone = Split-Path $mainTree -Leaf
$folder = if ($clone -ceq 'main') { 'worktrees' } else { "$clone-worktrees" }
$tree = Join-Path (Split-Path $mainTree) "$folder/RelayFinch-$Issue"
