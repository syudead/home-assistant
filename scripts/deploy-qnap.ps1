# Windows から QNAP に home-assistant を入れるか、新しい版に更新する。
# トークンはユーザー環境変数 NATURE_REMO_TOKEN から読み、SSH で送る。画面や引数には出さない。
param(
    [Parameter(Mandatory)][string]$Nas,
    [string]$User,
    [ValidatePattern('^https://[A-Za-z0-9.-]+(:\d+)?/?$')]
    [string]$Site,    # LAN の HTTPS のリバースプロキシ越しに開くときのアドレス。1度渡せば NAS に残る
    [switch]$Voice,   # iPad の画面で「Hey Muse」を使えるようにする。初回だけ、Muse アプリへの登録もする
    [switch]$Pair,    # Muse アプリで端末を消したときなどに、登録をやり直す
    [string]$Log = "$env:TEMP\deploy-qnap.log"
)
$ErrorActionPreference = 'Stop'

# 登録に使う Bluetooth は、標準の Windows PowerShell(5.1)からしか使えない
if ($Voice -and $PSVersionTable.PSVersion.Major -gt 5) {
    $forward = @('-Nas', $Nas, '-Voice', '-Log', $Log)
    if ($User) { $forward += '-User', $User }
    if ($Pair) { $forward += '-Pair' }
    if ($Site) { $forward += '-Site', $Site }
    powershell.exe -NoProfile -ExecutionPolicy Bypass -File $PSCommandPath @forward
    exit $LASTEXITCODE
}

$token = [Environment]::GetEnvironmentVariable('NATURE_REMO_TOKEN', 'User')
if (-not $token) { throw 'ユーザー環境変数 NATURE_REMO_TOKEN がありません' }
if (-not $User) { $User = Read-Host 'NAS の管理者のユーザー名' }

# Muse への登録は、Bluetooth のある PC で行ってから NAS に移す。使うたびに新しくなるトークンが入っているので、
# NAS に入ったら PC からは消す。
$pairing = @()
if ($Voice) {
    $voiceDir = "$env:LOCALAPPDATA\HomeAssistantVoice"
    $panelState = "$voiceDir\panel-state"
    $moved = "$voiceDir\panel-moved.txt"
    if ($Pair) { Remove-Item $moved, $panelState -Recurse -Force -ErrorAction SilentlyContinue }
    if (-not (Test-Path $moved)) {
        if (-not (Test-Path "$panelState\pairing.json")) {
            & powershell.exe -NoProfile -ExecutionPolicy Bypass -File "$(Split-Path $PSScriptRoot)\voice\pc.ps1" -PrepareOnly
            if ($LASTEXITCODE) { throw '登録に使うものを用意できませんでした' }
            . "$(Split-Path $PSScriptRoot)\voice\common.ps1"
            . "$(Split-Path $PSScriptRoot)\voice\bridge.ps1"
            $sdkToken = Get-MuseSdkToken
            $problem = [MuseBridge]::Problem()
            if ($problem) { throw "登録できません: $problem" }
            $env:MUSEGADGET_STATE_DIR = $panelState
            $info = New-Object Diagnostics.ProcessStartInfo $python, "`"$(Split-Path $PSScriptRoot)\voice\windows.py`" pair"
            if (-not (Invoke-MusePairing $info $sdkToken -Done 'result paired' -Prepare { param($to) $to.WriteLine($sdkToken) })) {
                throw '登録できませんでした。もう一度実行してください'
            }
            Write-Host 'Muse に登録しました'
        }
        $pairing = 'identity.json', 'pairing.json', 'sdk_token' | ForEach-Object { [IO.File]::ReadAllText("$panelState\$_").Trim() }
    }
}

# 1回の接続で送るため、区切り行を挟んで1本にまとめる
$mark = '=====' + [guid]::NewGuid().ToString('N')
$repo = Split-Path $PSScriptRoot
$payload = @(
    [IO.File]::ReadAllText("$repo\compose.yaml")
    $mark
    [IO.File]::ReadAllText("$PSScriptRoot\deploy-qnap.sh")
    $mark
    [IO.File]::ReadAllText("$PSScriptRoot\update-qnap.sh")
    $mark
    $token.Trim()
    foreach ($file in $pairing) { $mark; $file }
) -join "`n"

$tmp = '/tmp/home-assistant-' + [guid]::NewGuid().ToString('N')
$opt = '-o', 'StrictHostKeyChecking=accept-new'
# 先頭の空行は、PowerShell が BOM を付けた場合に備えたもの(1行目は捨てる)
$receive = "umask 077 && mkdir $tmp && cd $tmp && tr -d '\r' | awk -v m=$mark 'BEGIN{f=1} NR==1{next} `$0==m{f++;next} {print > (f)}'"
# Tee-Object は行単位で表示するので、改行のない sudo の案内は見えない。代わりに1行出しておく
$address = if ($Site) { $Site.TrimEnd('/') }
$run = "s=; [ `$(id -u) = 0 ] || { s=sudo; echo 'NAS password again (for sudo):'; }; `$s sh $tmp/2 $tmp/1 $tmp/3 $tmp/4 $tmp/5 $tmp/6 $tmp/7 $address; r=`$?; rm -f $tmp/[1-7]; rmdir $tmp; exit `$r"

Write-Host 'NAS のパスワードを入力してください(2〜3回聞かれます。入力中は何も表示されません)'
$OutputEncoding = [Text.UTF8Encoding]::new($false)
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
"`n$payload" | ssh @opt "$User@$Nas" $receive
if ($LASTEXITCODE) { throw 'NAS に送れませんでした' }
ssh -tt @opt "$User@$Nas" $run | Tee-Object -FilePath $Log
if ($LASTEXITCODE) { throw 'NAS での起動に失敗しました' }
if ($pairing) {
    Set-Content $moved "NAS に移しました。やり直すには deploy-qnap.ps1 -Voice -Pair を実行します"
    Remove-Item $panelState -Recurse -Force
}
Write-Host "http://${Nas}:8123/ で開けます"
if ((Get-Content $Log -Raw) -match 'SITE_OK: (\S+)') { Write-Host "iPad では $($Matches[1])/panel/ を開いてください" }
