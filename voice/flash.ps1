# Windows から音声端末にファームウェアを書き込み、SDK トークンを入れて「Hey Muse」の待ち受けを始める。
# トークンはユーザー環境変数 MUSE_SDK_TOKEN から読み、USB で端末にだけ送る。画面や引数には出さない。
param(
    [Parameter(Mandatory)][string]$Zip,    # voice/build.sh が作った voice-<機種>.zip
    [Parameter(Mandatory)][string]$Port,   # COM3 など
    [string]$BackupDir = "$env:LOCALAPPDATA\home-assistant\voice-backup"
)
$ErrorActionPreference = 'Stop'

# Watcher は、出荷時データの退避と低速の書き込みが別に要る
if ((Split-Path $Zip -Leaf) -like 'voice-watcher*') { throw 'Watcher はこのスクリプトでは書き込めません(voice/README.md を参照)' }

$token = [Environment]::GetEnvironmentVariable('MUSE_SDK_TOKEN', 'User')
if (-not $token) { throw 'ユーザー環境変数 MUSE_SDK_TOKEN がありません' }
$token = $token.Trim()
if ($token -cnotmatch '^mgst_[A-Za-z0-9_-]{43}$') { throw 'MUSE_SDK_TOKEN が SDK トークンの形ではありません' }

$work = Join-Path $env:TEMP ('voice-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory $work | Out-Null

function Invoke-Esptool {
    & "$work\esptool-windows-amd64\esptool.exe" --chip esp32s3 --port $Port @args
    if ($LASTEXITCODE) { throw "esptool が失敗しました: $($args -join ' ')" }
}

# 1行送り、期待する応答が来るまで3秒ごとに送り直す。再起動中はポートが消えるので開き直す
function Send-Line([string]$Line, [string]$Expect, [string]$Reject, [int]$Seconds) {
    $deadline = (Get-Date).AddSeconds($Seconds)
    $serial = $null
    $text = ''
    $next = Get-Date
    try {
        while ((Get-Date) -lt $deadline) {
            try {
                if (-not $serial) {
                    $serial = [IO.Ports.SerialPort]::new($Port, 115200)
                    # 制御線を動かすと端末がリセットされる
                    $serial.DtrEnable = $false
                    $serial.RtsEnable = $false
                    $serial.WriteTimeout = 1000
                    $serial.Open()
                }
                if ((Get-Date) -ge $next) {
                    $serial.Write("$Line`n")
                    $next = (Get-Date).AddSeconds(3)
                }
                $text += $serial.ReadExisting()
            } catch {
                if ($serial) { try { $serial.Dispose() } catch { } }
                $serial = $null
            }
            if ($text -match $Expect) { return }
            if ($Reject -and $text -match $Reject) { throw "端末が拒否しました: $($Matches[0])" }
            Start-Sleep -Milliseconds 200
        }
    } finally {
        if ($serial) { try { $serial.Dispose() } catch { } }
    }
    throw '端末から応答がありません。端末をリセットして、もう一度実行してください'
}

try {
    $tool = "$work\esptool.zip"
    $ProgressPreference = 'SilentlyContinue'
    [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
    Invoke-WebRequest -UseBasicParsing 'https://github.com/espressif/esptool/releases/download/v5.4.0/esptool-v5.4.0-windows-amd64.zip' -OutFile $tool
    if ((Get-FileHash $tool -Algorithm SHA256).Hash -ne 'b7f6b9dd301a210b31f4829118c909c84aae23107f9ca1fdc14ccf4d7384be2e') { throw 'esptool のハッシュが一致しません' }
    Expand-Archive $tool $work
    Expand-Archive $Zip "$work\firmware"

    # 元のファームウェアに戻せるよう、最初の1回だけ全体を退避する
    $mac = Invoke-Esptool --after no-reset read-mac | Select-String 'MAC:\s+([0-9a-fA-F:]{17})' | Select-Object -First 1
    if (-not $mac) { throw '端末の MAC アドレスを読めませんでした' }
    $backup = Join-Path $BackupDir (($mac.Matches[0].Groups[1].Value -replace ':', '') + '.bin')
    if (-not (Test-Path $backup)) {
        New-Item -ItemType Directory -Force $BackupDir | Out-Null
        Write-Host '元のファームウェアを退避しています(数分かかります)'
        Invoke-Esptool --after no-reset read-flash 0 ALL "$backup.part"
        Move-Item "$backup.part" $backup
    }

    Push-Location "$work\firmware"
    try { Invoke-Esptool --after watchdog-reset write-flash '@flash_args' } finally { Pop-Location }

    Send-Line ">sdk_token=$token" '@sdk_token ok' '@sdk_token error \S+' 60
    Start-Sleep -Seconds 3   # トークンを保存した端末は自分で再起動する
    Send-Line '>wake.on' '@wake \{"enabled":true' '' 60
} finally {
    Remove-Item -Recurse -Force $work
}
Write-Host '書き込みました。Muse アプリの Settings > Devices から端末を追加してください'
Write-Host "元のファームウェア: $backup"
