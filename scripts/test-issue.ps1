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
    if ($args[0] -eq 'api') { return '{"state":"open","title":"test"}' }
    if ($args[1] -eq 'create' -and "$args" -match 'Closes #7' -and "$args" -match 'v1.0.0 - no release') {
        $calls.created++
        return
    }
    if ($args -contains 'merged') { return (@{headRefOid=$mergedTip;isCrossRepository=$false} | ConvertTo-Json) }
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
    Assert-Rejected { & "$PSScriptRoot/issue-start.ps1" 7 } 'Existing worktree'
    $tree = "$root/RelayFinch-worktrees/RelayFinch-7"
    $pr = "$PSScriptRoot/issue-pr.ps1"
    $cleanup = "$PSScriptRoot/issue-cleanup.ps1"
    Assert-Rejected { & $pr 7 change tested low } 'Wrong issue branch'
    Push-Location $tree
    try {
        Set-Content example.txt test
        Assert-Rejected { & $pr 7 change tested low } 'Uncommitted'
        git add example.txt
        git commit -m 'test #7'
        $calls = @{created=0}
        & $pr 7 change tested low
        & $pr 7 change tested low
        if ($calls.created -ne 1) { throw 'Expected one PR' }
    } finally { Pop-Location }
    $mergedTip = git rev-parse main
    Assert-Rejected { & $cleanup 7 } 'No merged PR'
    $mergedTip = git rev-parse fix/7-example
    git merge --ff-only fix/7-example
    Set-Content "$tree/example.txt" changed
    Assert-Rejected { & $cleanup 7 } "Uncommitted"
    git -C $tree restore example.txt
    & $cleanup 7 -WhatIf
    & $cleanup 7
    if (Test-Path $tree) { throw 'Worktree remains' }
} finally {
    Pop-Location
    if ((Split-Path $root -Leaf) -match '^issue test [0-9a-f-]{36}$') {
        Remove-Item -LiteralPath $root -Recurse -Force
    }
}
