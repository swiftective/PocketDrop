# Optional Windows resource build. This is not needed for a normal Go build.
$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
try {
    go run -trimpath icon.go
    if ($LASTEXITCODE) { throw 'Failed to generate icon' }
    zig rc /fo app.res app.rc
    if ($LASTEXITCODE) { throw 'Resource compilation failed' }
    & "$env:WINDIR\Microsoft.NET\Framework64\v4.0.30319\cvtres.exe" /nologo /machine:x64 /out:app.obj app.res
    if ($LASTEXITCODE) { throw 'COFF conversion failed' }

    $b = [IO.File]::ReadAllBytes((Join-Path $PSScriptRoot 'app.obj'))
    # Omit build paths, timestamps and the compiler-specific debug symbol.
    [Array]::Clear($b,4,4)
    for ($i=0; $i -lt [BitConverter]::ToUInt16($b,2); $i++) {
        $s=20+40*$i
        if ([Text.Encoding]::ASCII.GetString($b,$s,8) -eq '.debug$S') {
            [Array]::Clear($b,[BitConverter]::ToInt32($b,$s+20),[BitConverter]::ToInt32($b,$s+16))
        }
    }
    $offset=[BitConverter]::ToInt32($b,8)
    if ([Text.Encoding]::ASCII.GetString($b,$offset,8) -eq '@comp.id') {
        [BitConverter]::GetBytes([int16]-2).CopyTo($b,$offset+12) # IMAGE_SYM_DEBUG
    }
    [IO.File]::WriteAllBytes((Join-Path $PSScriptRoot '..\resources_windows_amd64.syso'),$b)
    Remove-Item -LiteralPath 'app.obj','app.res'
} finally {
    Pop-Location
}

