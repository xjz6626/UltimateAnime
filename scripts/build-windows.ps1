param(
    [Parameter(Mandatory = $true)]
    [string]$MpvExecutable,
    [string]$OutputName = 'UltimateAnime-embedded.exe'
)

$ErrorActionPreference = 'Stop'
$source = Get-Item -LiteralPath $MpvExecutable
if ($source.PSIsContainer -or $source.Name -ne 'mpv.exe') {
    throw 'MpvExecutable must point to a Windows x64 mpv.exe.'
}

Push-Location (Join-Path $PSScriptRoot '..')
try {
    $bundlePath = Join-Path (Get-Location) 'player/runtime/mpv.exe.gz'
    [IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($bundlePath)) | Out-Null
    $temporary = "$bundlePath.$PID.tmp"
    try {
        $inputStream = $source.OpenRead()
        try {
            $outputStream = [IO.File]::Create($temporary)
            try {
                $gzipStream = [IO.Compression.GZipStream]::new($outputStream, [IO.Compression.CompressionLevel]::Optimal, $true)
                try { $inputStream.CopyTo($gzipStream) }
                finally { $gzipStream.Dispose() }
            }
            finally { $outputStream.Dispose() }
        }
        finally { $inputStream.Dispose() }
        Move-Item -LiteralPath $temporary -Destination $bundlePath -Force
    }
    finally {
        if (Test-Path -LiteralPath $temporary) { Remove-Item -LiteralPath $temporary }
    }

    wails build -platform windows/amd64 -tags bundled_mpv -o $OutputName
    if ($LASTEXITCODE -ne 0) { throw "Wails build failed ($LASTEXITCODE)." }
}
finally { Pop-Location }
