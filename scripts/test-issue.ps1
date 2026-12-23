#requires -Version 7.0
$ErrorActionPreference = 'Stop'
$root = (New-Item -ItemType Directory -Path (Join-Path ([IO.Path]::GetTempPath()) "issue test $([guid]::NewGuid())")).FullName
$gitExe = (Get-Command git -CommandType Application)[0].Source
function git {
    if ($args[0] -eq 'remote' -and $args[1] -eq 'get-url') {
        return 'git@github.com:example/test.git'
    }
    & $gitExe @args
    if ($LASTEXITCODE) { throw "git $args failed" }
}
function gh {
    if ($args[0] -eq 'api' -and $closed) { return '{"state":"closed"}' }
    if ($args[0] -eq 'api') { return '{"state":"open","title":"test"}' }
    if ($args[1] -eq 'create' -and "$args" -match 'Closes #7' -and "$args" -match 'v1.0.0 - no release') {
        $calls.created++
        return
    }
    if ($args -contains 'merged') {
        if ($lateFile) { Set-Content "$tree/ignored.txt" keep }
        return (@{headRefName='fix/7-example';headRefOid=$mergedTip;isCrossRepository=$false} | ConvertTo-Json)
    }
    if ($calls.created) { return '[{"url":"existing"}]' }
    return '[]'
}
function Assert-Rejected($action, $pattern) {
    try { & $action } catch {
        if ("$_" -match $pattern) { return }
        throw
    }
    throw "Expected rejection: $pattern"
}
Push-Location $root
try {
    git init --bare -b main remote.git
    git init -b main RelayFinch
    Set-Location RelayFinch
    git config user.name test
    git config user.email test@example.invalid
    git config commit.gpgsign false
    git remote add origin "$root/remote.git"
    New-Item -ItemType Directory plugin | Out-Null
    Set-Content plugin/plugin.json '{"version":"1.0.0"}'
    git add plugin/plugin.json
    git commit -m init
    git push origin main
    & "$PSScriptRoot/issue-start.ps1" 7 fix example
    $start = "$PSScriptRoot/issue-start.ps1"
    Assert-Rejected { & $start 7 feat } 'differs'
    Assert-Rejected { & $start 7 fix other } 'differs'
    git branch feat/7-conflict
    Assert-Rejected { & $start 7 } 'Expected one'
    git branch -d feat/7-conflict
    $tree = "$root/RelayFinch-worktrees/RelayFinch-7"
    $pr = "$PSScriptRoot/issue-pr.ps1"
    $cleanup = "$PSScriptRoot/issue-cleanup.ps1"
    git worktree add --force "$root/duplicate" fix/7-example
    Assert-Rejected { & $start 7 } 'exactly one checkout'
    Assert-Rejected { & $cleanup 7 } 'exactly one checkout'
    git -C "$root/duplicate" switch --detach
    Assert-Rejected { & $pr 7 change tested low } 'Wrong issue branch'
    $custom = "$root/custom tree"
    git worktree move $tree $custom
    if ([IO.Path]::GetFullPath((& $start 7)[-1]) -cne [IO.Path]::GetFullPath($custom)) { throw 'Wrong reuse' }
    Assert-Rejected { & $cleanup 7 } 'custom worktree'
    git worktree move $custom $tree
    Push-Location $tree
    try {
        Set-Content example.txt test
        & $start 7 fix example
        if ((Get-Content example.txt) -ne 'test') { throw 'Lost changes' }
        Assert-Rejected { & $pr 7 change tested low } 'Uncommitted'
        git add example.txt
        git commit -m 'test #7'
        $calls = @{created=0}
        & $pr 7 change tested low
        & $pr 7 change tested low
        if ($calls.created -ne 1) { throw 'Expected one PR' }
    } finally { Pop-Location }
    $mergedTip = git rev-parse main
    Assert-Rejected { & $cleanup 7 } 'closed issue'
    $closed = $true
    Assert-Rejected { & $cleanup 7 } 'No merged PR'
    $mergedTip = git rev-parse fix/7-example
    git merge --ff-only fix/7-example
    Set-Content "$tree/example.txt" changed
    Assert-Rejected { & $cleanup 7 } "Uncommitted"
    git -C $tree update-index --assume-unchanged example.txt
    Assert-Rejected { & $cleanup 7 } 'assume-unchanged'
    git -C $tree update-index --no-assume-unchanged example.txt
    git -C $tree restore example.txt
    Add-Content .git/info/exclude 'ignored.txt'
    $lateFile = $true
    Assert-Rejected { & $cleanup 7 } 'ignored files'
    if ((Get-Content "$tree/ignored.txt") -ne 'keep') { throw 'Lost ignored file' }
    $lateFile = $false
    Remove-Item -LiteralPath "$tree/ignored.txt"
    & $cleanup 7 -WhatIf
    & $cleanup 7
    if (Test-Path $tree) { throw 'Worktree remains' }
} finally {
    Pop-Location
    if ((Split-Path $root -Leaf) -match '^issue test [0-9a-f-]{36}$') {
        Remove-Item -LiteralPath $root -Recurse -Force
    }
}
