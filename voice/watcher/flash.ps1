# SenseCAP Watcher に「Hey Muse」で話せる音声端末のファームウェアを書き込む。更新もこれで行う。
# 先に工場出荷時のデータを %LOCALAPPDATA%\HomeAssistantVoice\backup へ退避し、退避できなければ書き込まない。
# SDK トークンはユーザー環境変数 MUSE_SDK_TOKEN から読み、USB で端末にだけ送る。画面や引数には出さない。
param(
    [string]$Port,          # COM5 など。省くと自分で探す
    [switch]$Restore,       # 工場出荷時のデータを書き戻す
    [switch]$PrepareOnly,   # 必要なものを置くだけで、端末には触れない
    [string]$Firmware       # ダウンロードせず、このファイルを使う(テスト用)
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
. "$(Split-Path $PSScriptRoot)\common.ps1"

Install-Python
Install-Once 'esptool' 'python 3.13.17 / esptool 5.4.0' { Install-Package 'esptool==5.4.0' }
$version = 'watcher-1'
$sha256 = 'a49b8cfc04c8a897cb99842e256a38b5636dbd04aaa469f356cd00b45d65b40a'
$zip = "$root\$version.zip"
if ($Firmware) { $zip = $Firmware }
elseif (-not $Restore -and -not (Test-Path $zip)) {
    Move-Item (Get-Verified "https://github.com/syudead/home-assistant/releases/download/$version/watcher.zip" $sha256) $zip
}
$backup = "$root\backup"
[void][IO.Directory]::CreateDirectory($backup)
if ($PrepareOnly) { Write-Host 'PREPARED'; exit 0 }

if (-not $Port) {
    # 2つあるポートの後のほう(MI_02)が書き込み先。前のほうはカメラのチップ
    $found = @(Get-CimInstance Win32_PnPEntity -Filter "DeviceID LIKE '%VID_1A86&PID_55D2&MI_02%'" |
        Where-Object { $_.Name -match '\(COM\d+\)' })
    if ($found.Count -eq 1 -and $found[0].Name -match '\((COM\d+)\)') { $Port = $Matches[1] }
}
$chosen = @()
if ($Port) { $chosen = '--port', $Port }
if ($Restore) { & $python "$PSScriptRoot\flash.py" restore $backup @chosen }
else { Get-MuseSdkToken | & $python "$PSScriptRoot\flash.py" install $zip $backup @chosen }
if ($LASTEXITCODE) { throw '終わりませんでした。上の案内を確かめてください' }
if (-not $Restore) { Write-Host 'スマートフォンの Muse アプリで、設定 > デバイス から MuseGadget-… を追加してください' }
