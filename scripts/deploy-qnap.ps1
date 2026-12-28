# Windows から QNAP に home-assistant を入れるか、新しい版に更新する。
# トークンなどの設定はユーザー環境変数から読み、SSH で送る。画面や引数には出さない。
param(
    [Parameter(Mandatory)][string]$Nas,
    [string]$User,
    [string]$Log = "$env:TEMP\deploy-qnap.log"
)
$ErrorActionPreference = 'Stop'

$settings = foreach ($name in 'NATURE_REMO_TOKEN', 'ANDROIDTV_HOST', 'ANDROIDTV_NAME', 'ANDROIDTV_CREDENTIAL', 'DIGA_HOST', 'DIGA_NAME') {
    $value = [Environment]::GetEnvironmentVariable($name, 'User')
    if ($value) { "$name=$($value.Trim())" }
}
if (-not ($settings -like 'NATURE_REMO_TOKEN=*')) { throw 'ユーザー環境変数 NATURE_REMO_TOKEN がありません' }
if (-not $User) { $User = Read-Host 'NAS の管理者のユーザー名' }

# 1回の接続で4つのファイルを送るため、区切り行を挟んで1本にまとめる
$mark = '=====' + [guid]::NewGuid().ToString('N')
$root = Split-Path $PSScriptRoot
$payload = @(
    [IO.File]::ReadAllText("$root\compose.yaml")
    $mark
    [IO.File]::ReadAllText("$PSScriptRoot\deploy-qnap.sh")
    $mark
    [IO.File]::ReadAllText("$PSScriptRoot\update-qnap.sh")
    $mark
    $settings
) -join "`n"

$tmp = '/tmp/home-assistant-' + [guid]::NewGuid().ToString('N')
$opt = '-o', 'StrictHostKeyChecking=accept-new'
# 先頭の空行は、PowerShell が BOM を付けた場合に備えたもの(1行目は捨てる)
$receive = "umask 077 && mkdir $tmp && cd $tmp && tr -d '\r' | awk -v m=$mark 'BEGIN{f=1} NR==1{next} `$0==m{f++;next} {print > (f)}'"
# Tee-Object は行単位で表示するので、改行のない sudo の案内は見えない。代わりに1行出しておく
$run = "s=; [ `$(id -u) = 0 ] || { s=sudo; echo 'NAS password again (for sudo):'; }; `$s sh $tmp/2 $tmp/1 $tmp/3 $tmp/4; r=`$?; rm -f $tmp/1 $tmp/2 $tmp/3 $tmp/4; rmdir $tmp; exit `$r"

Write-Host 'NAS のパスワードを入力してください(2〜3回聞かれます。入力中は何も表示されません)'
$OutputEncoding = [Text.UTF8Encoding]::new($false)
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
"`n$payload" | ssh @opt "$User@$Nas" $receive
if ($LASTEXITCODE) { throw 'NAS に送れませんでした' }
ssh -tt @opt "$User@$Nas" $run | Tee-Object -FilePath $Log
if ($LASTEXITCODE) { throw 'NAS での起動に失敗しました' }
Write-Host "http://${Nas}:8123/ で開けます"
