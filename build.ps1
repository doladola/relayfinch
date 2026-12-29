$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
$prev = $env:GOOS, $env:GOARCH, $env:CGO_ENABLED
try {
    $targets = foreach ($os in 'windows','linux') {
        $folder = "dist/$os-amd64/relayfinch"
        foreach ($stale in 'SKILL.md','references') {
            if (Test-Path -LiteralPath (Join-Path $folder $stale)) {
                throw "Refusing to reuse legacy CLI output '$folder' containing $stale. Move or delete the old directory and build into a fresh directory; no files were changed."
            }
        }
        [pscustomobject]@{ OS = $os; Folder = $folder }
    }
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    foreach ($target in $targets) {
        $env:GOOS = $target.OS
        $folder = $target.Folder
        New-Item -ItemType Directory -Force -Path "$folder/bin", "$folder/resources" | Out-Null
        Copy-Item -Recurse -Force -Path "resources/*" -Destination "$folder/resources"
        $name = if ($target.OS -eq 'windows') { 'relayfinch.exe' } else { 'relayfinch' }
        go build -trimpath -o "$folder/bin/$name" ./cmd/relayfinch
        if ($LASTEXITCODE) { throw "Build failed on $($target.OS)" }
        Get-FileHash "$folder/bin/$name"
    }
} finally {
    $env:GOOS, $env:GOARCH, $env:CGO_ENABLED = $prev
    Pop-Location
}
