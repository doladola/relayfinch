#requires -Version 7.0
$ErrorActionPreference = 'Stop'
$root = (New-Item -ItemType Directory -Path (Join-Path ([IO.Path]::GetTempPath()) "issue test $([guid]::NewGuid())")).FullName
$gitExe = (Get-Command git -CommandType Application)[0].Source
$calls = @{ created = 0; lists = 0 }
$closed = $false
$lateFile = $false
$mergedTip = ''
$openPrUrl = $null
$crossRepoOpen = $false
$mergedSameRepo = $false
$mergedCrossRepo = $false
$receiptLoss = $false
$receiptCreatesPr = $false
$createdUrl = 'https://github.com/example/test/pull/42'
$prState = @{ createdPrUrl = $null }
function git {
    if ($args[0] -eq 'remote' -and $args[1] -eq 'get-url') {
        return 'git@github.com:example/test.git'
    }
    & $gitExe @args
    if ($LASTEXITCODE) { throw "git $args failed" }
}
function Get-GhArg([object[]]$Values, [string]$Name) {
    for ($i = 0; $i -lt $Values.Count - 1; $i++) {
        if ($Values[$i] -is [string] -and $Values[$i] -ceq $Name) { return $Values[$i + 1] }
    }
    throw "gh missing $Name"
}
function ConvertTo-JsonArray($Items) {
    $entries = @($Items)
    if ($entries.Count -eq 0) { return '[]' }
    $parts = @($entries | ForEach-Object { ConvertTo-Json -InputObject $_ -Compress })
    return '[' + ($parts -join ',') + ']'
}
function gh {
    $global:LASTEXITCODE = 0
    if ($args[0] -eq 'api') {
        if ($args.Count -ne 2 -or $args[1] -cne 'repos/example/test/issues/7') {
            throw "Unexpected gh api arguments: $args"
        }
        if ($closed) { return '{"state":"closed"}' }
        return '{"state":"open","title":"test"}'
    }
    if ($args.Count -lt 2 -or $args[0] -cne 'pr') { throw "Unexpected gh command: $args" }
    if ($args[1] -eq 'list') {
        $state = Get-GhArg $args '--state'
        $json = Get-GhArg $args '--json'
        $repoArg = Get-GhArg $args '--repo'
        $headArg = Get-GhArg $args '--head'
        $baseArg = Get-GhArg $args '--base'
        if ($json -isnot [string]) { throw 'gh --json argument was split' }
        $expected = switch ($state) {
            'open' { 'url,isCrossRepository' }
            'merged' { 'headRefName,headRefOid,isCrossRepository' }
            default { throw "Unexpected gh pr list state: $state" }
        }
        if ($json -cne $expected) { throw "Unexpected gh --json argument: $json" }
        if ($repoArg -cne 'example/test' -or $headArg -cne 'fix/7-example' -or $baseArg -cne 'main') {
            throw "Unexpected gh pr list arguments: $args"
        }
        $calls.lists++
        if ($invalidList) { return '[{"url":"unknown"}]' }
        if ($state -eq 'merged') {
            if ($lateFile) { Set-Content "$tree/ignored.txt" keep }
            $items = @()
            if ($mergedCrossRepo) {
                $items += @{ headRefName = 'fix/7-example'; headRefOid = $mergedTip; isCrossRepository = $true }
            }
            if ($mergedSameRepo) {
                $items += @{ headRefName = 'fix/7-example'; headRefOid = $mergedTip; isCrossRepository = $false }
            }
            return ConvertTo-JsonArray $items
        }
        $items = @()
        if ($crossRepoOpen) {
            $items += @{ url = 'https://github.com/other/test/pull/9'; isCrossRepository = $true }
        }
        if ($openPrUrl) {
            $items += @{ url = $openPrUrl; isCrossRepository = $false }
        } elseif ($prState.createdPrUrl) {
            $items += @{ url = $prState.createdPrUrl; isCrossRepository = $false }
        }
        return ConvertTo-JsonArray $items
    }
    if ($args[1] -eq 'create') {
        $repoArg = Get-GhArg $args '--repo'
        $baseArg = Get-GhArg $args '--base'
        $headArg = Get-GhArg $args '--head'
        $titleArg = Get-GhArg $args '--title'
        $bodyArg = Get-GhArg $args '--body'
        if ($repoArg -cne 'example/test' -or $baseArg -cne 'main' -or $headArg -cne 'fix/7-example' -or
            $titleArg -cne 'test (#7)' -or $bodyArg -notmatch 'Closes #7' -or
            $bodyArg -notmatch 'v1\.0\.0 - no release') {
            throw "Unexpected gh pr create arguments: $args"
        }
        $calls.created++
        if ($receiptLoss) {
            if ($receiptCreatesPr) { $prState.createdPrUrl = $createdUrl }
            $global:LASTEXITCODE = 1
            return
        }
        $prState.createdPrUrl = $createdUrl
        return $createdUrl
    }
    throw "Unexpected gh pr command: $args"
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
        Set-Content example.txt test -NoNewline
        & $start 7 fix example
        if ((Get-Content example.txt) -ne 'test') { throw 'Lost changes' }
        Assert-Rejected { & $pr 7 change tested low } 'Uncommitted'
        git add example.txt
        git commit -m 'test #7'
        $invalidList = $true
        Assert-Rejected { & $pr 7 change tested low } 'Invalid PR entry'
        if ($calls.created) { throw 'Created PR after invalid lookup' }
        $invalidList = $false
        $out = @(& $pr 7 change tested low)
        if ($calls.created -ne 1 -or $calls.lists -lt 1) { throw 'Expected first PR creation' }
        if (($out -join "`n") -cnotmatch [regex]::Escape($createdUrl)) { throw 'Missing created PR URL' }
        $lists = $calls.lists
        $out = @(& $pr 7 change tested low)
        if ($calls.created -ne 1 -or $calls.lists -le $lists) {
            throw "Expected existing PR reuse (created=$($calls.created), lists=$($calls.lists), before=$lists, cached=$($prState.createdPrUrl))"
        }
        if (($out -join "`n") -cnotmatch [regex]::Escape($createdUrl)) { throw 'Missing existing PR URL' }
        $prState.createdPrUrl = $null
        $openPrUrl = 'https://github.com/example/test/pull/43'
        $crossRepoOpen = $true
        $out = @(& $pr 7 change tested low)
        if ($calls.created -ne 1) { throw "Cross-repo PR was mistaken for existing (created=$($calls.created))" }
        if (($out -join "`n") -cnotmatch [regex]::Escape($openPrUrl)) { throw 'Wrong PR URL' }
        $openPrUrl = $null
        $out = @(& $pr 7 change tested low)
        if ($calls.created -ne 2) { throw "Expected create despite cross-repo PR (created=$($calls.created))" }
        if (($out -join "`n") -cnotmatch [regex]::Escape($createdUrl)) { throw 'Missing created URL' }
        $prState.createdPrUrl = $null
        $crossRepoOpen = $false
        $receiptLoss = $true
        $receiptCreatesPr = $true
        $before = $calls.created
        $out = @(& $pr 7 change tested low)
        if ($calls.created -ne $before + 1) { throw "Expected one create attempt after lost receipt (created=$($calls.created), before=$before)" }
        if (($out -join "`n") -cnotmatch [regex]::Escape($createdUrl)) { throw 'Missing reconciled PR URL' }
        $prState.createdPrUrl = $null
        $crossRepoOpen = $true
        $receiptCreatesPr = $false
        $before = $calls.created
        try {
            & $pr 7 change tested low
            throw 'Expected failed receipt reconciliation'
        } catch {
            if ("$_" -notmatch 'gh failed \(1\)') { throw }
        }
        if ($calls.created -ne $before + 1) { throw "Expected no duplicate create attempt (created=$($calls.created), before=$before)" }
        $receiptLoss = $false
        $crossRepoOpen = $false
        $prState.createdPrUrl = $null
    } finally { Pop-Location }
    $mergedTip = git rev-parse main
    Assert-Rejected { & $cleanup 7 } 'closed issue'
    $closed = $true
    $mergedSameRepo = $true
    Assert-Rejected { & $cleanup 7 } 'No merged PR'
    $mergedTip = git rev-parse fix/7-example
    git merge --ff-only fix/7-example
    $mergedSameRepo = $false
    $mergedCrossRepo = $true
    Assert-Rejected { & $cleanup 7 } 'No merged PR'
    if (!(Test-Path $tree)) { throw 'Removed worktree for cross-repo PR' }
    $mergedCrossRepo = $false
    $mergedSameRepo = $true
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
