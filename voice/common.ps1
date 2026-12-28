# pc.ps1 と watcher/flash.ps1 が使う共通の部品。使うものは %LOCALAPPDATA%\HomeAssistantVoice にだけ置く。
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
Add-Type -AssemblyName System.IO.Compression.FileSystem

$root = "$env:LOCALAPPDATA\HomeAssistantVoice"
$python = "$root\python\python.exe"
[void][IO.Directory]::CreateDirectory($root)
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
$env:PYTHONUTF8 = '1'
$env:PYTHONUNBUFFERED = '1'
$env:PYTHONDONTWRITEBYTECODE = '1'

# 中身を確かめてから使う
function Get-Verified([string]$Url, [string]$Sha256) {
    $file = "$root\download.tmp"
    Invoke-WebRequest -UseBasicParsing $Url -OutFile $file
    $actual = (Get-FileHash $file -Algorithm SHA256).Hash
    if ($actual -ne $Sha256) { Remove-Item $file; throw "ダウンロードしたものが想定と違います: $Url ($actual)" }
    $file
}

# 圧縮ファイルの $From の下だけを $To に取り出す
function Expand-Part([string]$File, [string]$From, [string]$To) {
    $zip = [IO.Compression.ZipFile]::OpenRead($File)
    try {
        foreach ($entry in $zip.Entries) {
            if (-not $entry.Name -or -not $entry.FullName.StartsWith($From)) { continue }
            $path = Join-Path $To $entry.FullName.Substring($From.Length)
            [void][IO.Directory]::CreateDirectory((Split-Path $path))
            [IO.Compression.ZipFileExtensions]::ExtractToFile($entry, $path, $true)
        }
    } finally { $zip.Dispose() }
    Remove-Item $File
}

# 1度入れたら、$Name の中身が $Version から変わるまで入れ直さない
function Install-Once([string]$Name, [string]$Version, [scriptblock]$Install) {
    $ready = "$root\$Name.txt"
    if ((Test-Path $ready) -and (Get-Content $ready -Raw).Trim() -eq $Version) { return }
    & $Install
    Set-Content $ready $Version
}

function Install-Python {
    Install-Once 'python' '3.13.17' {
        Write-Host "必要なものを $root に置いています(初回だけ、数分かかります)"
        Expand-Part (Get-Verified 'https://api.nuget.org/v3-flatcontainer/python/3.13.17/python.3.13.17.nupkg' `
            'dce409744b088f94c6e37ba41f8100c384c27e029e843237364c602d30d475e5') 'tools/' "$root\python"
    }
}

function Install-Package([string[]]$Package) {
    & $python -m pip install -q --no-warn-script-location --disable-pip-version-check @Package
    if ($LASTEXITCODE) { throw '部品を入れられませんでした' }
}

function Get-MuseSdkToken {
    $token = [Environment]::GetEnvironmentVariable('MUSE_SDK_TOKEN', 'User')
    if ($token -cnotmatch '^mgst_[A-Za-z0-9_-]{43}$') {
        throw 'ユーザー環境変数 MUSE_SDK_TOKEN に、https://gadgets.muse.ai/settings/sdk-tokens で発行したトークンを設定してください'
    }
    $token
}
