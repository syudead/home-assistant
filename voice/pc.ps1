# この PC のマイクとスピーカーで音声端末を動かす。「Hey Muse」と呼ぶと、本物の Muse との通話が始まる。
# 使うものは %LOCALAPPDATA%\HomeAssistantVoice にだけ置き、Windows の設定は変えない。フォルダを消せば元に戻る。
# 初回は、Muse アプリへの登録も行う。SDK トークンはユーザー環境変数 MUSE_SDK_TOKEN から読み、画面や引数には出さない。
param(
    [switch]$PrepareOnly,   # 必要なものを置くだけで、登録も待ち受けもしない
    [string]$Library        # 検出器をダウンロードせず、このファイルを使う(テスト用)
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

# Windows の Bluetooth の API は、標準の Windows PowerShell(5.1)からしか直接使えない
if ($PSVersionTable.PSVersion.Major -gt 5) {
    $forward = @()
    if ($PrepareOnly) { $forward += '-PrepareOnly' }
    if ($Library) { $forward += '-Library', $Library }
    powershell.exe -NoProfile -ExecutionPolicy Bypass -File $PSCommandPath @forward
    exit $LASTEXITCODE
}
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
Add-Type -AssemblyName System.IO.Compression.FileSystem

$root = "$env:LOCALAPPDATA\HomeAssistantVoice"
$sdk = (Select-String -Path "$PSScriptRoot\Dockerfile" -Pattern '^ARG SDK=(\w+)').Matches[0].Groups[1].Value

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

[void][IO.Directory]::CreateDirectory($root)
$python = "$root\python\python.exe"
$ready = "$root\ready.txt"
$versions = "python 3.13.17 / sdk $sdk / 1"
if (-not (Test-Path $ready) -or (Get-Content $ready -Raw).Trim() -ne $versions) {
    Write-Host "必要なものを $root に置いています(初回だけ、数分かかります)"
    Expand-Part (Get-Verified 'https://api.nuget.org/v3-flatcontainer/python/3.13.17/python.3.13.17.nupkg' `
        'dce409744b088f94c6e37ba41f8100c384c27e029e843237364c602d30d475e5') 'tools/' "$root\python"
    & $python -m pip install -q --disable-pip-version-check --only-binary :all: `
        sounddevice==0.5.6 cryptography==51.0.1 websockets==17.4 certifi==2026.11.20
    if ($LASTEXITCODE) { throw '部品を入れられませんでした' }
    Expand-Part (Get-Verified "https://github.com/facebookincubator/muse-gadget-sdk/archive/$sdk.zip" `
        '58f0dcfa7be9d213af2b583887746f9e913f1bd2f7e22f59335491508b6cbb34') "muse-gadget-sdk-$sdk/linux/src/musegadget/" "$root\python\Lib\site-packages\musegadget"
    if ($Library) { Copy-Item $Library "$root\muse_wakeword.dll" }
    else {
        Move-Item -Force (Get-Verified 'https://github.com/syudead/home-assistant/releases/download/wakeword-windows-1/muse_wakeword.dll' `
            'e14f1a3ae70c092a5d070761ed4a4d15f132d3037bc1e1abf56d758e15159f61') "$root\muse_wakeword.dll"
    }
    Set-Content $ready $versions
}

$env:MUSEGADGET_STATE_DIR = "$root\state"
$env:MUSE_WAKEWORD_LIBRARY = "$root\muse_wakeword.dll"
$env:VOICE_NAME = "音声端末($env:COMPUTERNAME)"
$env:PYTHONUTF8 = '1'
$env:PYTHONUNBUFFERED = '1'
$env:PYTHONDONTWRITEBYTECODE = '1'
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
if ($PrepareOnly) { Write-Host 'PREPARED'; exit 0 }

if (-not (Test-Path "$root\state\pairing.json")) {
    . "$PSScriptRoot\bridge.ps1"
    $token = Get-MuseSdkToken
    $problem = [MuseBridge]::Problem()
    if ($problem) { throw "登録できません: $problem" }
    $info = New-Object Diagnostics.ProcessStartInfo $python, "`"$PSScriptRoot\windows.py`" pair"
    if (-not (Invoke-MusePairing $info $token -Done 'result paired' -Prepare { param($to) $to.WriteLine($token) })) {
        throw '登録できませんでした。もう一度実行してください'
    }
    Write-Host '登録しました'
}
Write-Host '待ち受けを始めます。止めるには Ctrl+C を押してください'
& $python "$PSScriptRoot\windows.py" run
