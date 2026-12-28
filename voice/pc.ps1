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
. "$PSScriptRoot\common.ps1"
$sdk = (Select-String -Path "$PSScriptRoot\pi\install.sh" -Pattern '^sdk=(\w+)').Matches[0].Groups[1].Value

Install-Python
Install-Once 'voice' "python 3.13.17 / sdk $sdk / 1" {
    Install-Package '--only-binary', ':all:', 'sounddevice==0.5.6', 'cryptography==51.0.1', 'websockets==17.4', 'certifi==2026.11.20'
    Expand-Part (Get-Verified "https://github.com/facebookincubator/muse-gadget-sdk/archive/$sdk.zip" `
        '58f0dcfa7be9d213af2b583887746f9e913f1bd2f7e22f59335491508b6cbb34') "muse-gadget-sdk-$sdk/linux/src/musegadget/" "$root\python\Lib\site-packages\musegadget"
    if ($Library) { Copy-Item $Library "$root\muse_wakeword.dll" }
    else {
        Move-Item -Force (Get-Verified 'https://github.com/syudead/home-assistant/releases/download/wakeword-windows-1/muse_wakeword.dll' `
            'e14f1a3ae70c092a5d070761ed4a4d15f132d3037bc1e1abf56d758e15159f61') "$root\muse_wakeword.dll"
    }
}

$env:MUSEGADGET_STATE_DIR = "$root\state"
$env:MUSE_WAKEWORD_LIBRARY = "$root\muse_wakeword.dll"
$env:VOICE_NAME = "音声端末($env:COMPUTERNAME)"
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
