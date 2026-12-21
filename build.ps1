$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
$prev = $env:GOOS, $env:GOARCH, $env:CGO_ENABLED
try {
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    foreach ($os in 'windows','linux') {
        $env:GOOS = $os
        $folder = "dist/$os-amd64/relayfinch"
        New-Item -ItemType Directory -Force -Path "$folder/bin" | Out-Null
        foreach ($entry in 'SKILL.md','references','resources') {
            Copy-Item -Recurse -Force -LiteralPath "skill/relayfinch/$entry" -Destination $folder
        }
        $name = if ($os -eq 'windows') { 'relayfinch.exe' } else { 'relayfinch' }
        go build -trimpath -o "$folder/bin/$name" ./cmd/relayfinch
        if ($LASTEXITCODE) { throw "Build failed on $os" }
        Get-FileHash "$folder/bin/$name"
    }
} finally {
    $env:GOOS, $env:GOARCH, $env:CGO_ENABLED = $prev
    Pop-Location
}
