# reSpeaker をつないだ QNAP に音声端末を入れ、Muse アプリに登録する。
# 登録に使う Bluetooth は、この PC のものを使う。中継する中身は暗号化されていて、この PC には読めない。
# SDK トークンはユーザー環境変数 MUSE_SDK_TOKEN から読み、SSH で送る。画面や引数には出さない。
param(
    [string]$Nas,
    [string]$User,
    [switch]$CheckOnly   # Bluetooth の中継部品がこの PC で動くかだけを調べる
)
$ErrorActionPreference = 'Stop'

# Windows の Bluetooth の API は、標準の Windows PowerShell(5.1)からしか直接使えない
if ($PSVersionTable.PSVersion.Major -gt 5) {
    $forward = @()
    if ($Nas) { $forward += '-Nas', $Nas }
    if ($User) { $forward += '-User', $User }
    if ($CheckOnly) { $forward += '-CheckOnly' }
    powershell.exe -NoProfile -ExecutionPolicy Bypass -File $PSCommandPath @forward
    exit $LASTEXITCODE
}

. "$PSScriptRoot\bridge.ps1"
$problem = [MuseBridge]::Problem()
if ($CheckOnly) {
    if ($problem) { Write-Host "BRIDGE_OK: 部品は動きます。ただし、$problem" } else { Write-Host 'BRIDGE_OK: 登録に使えます' }
    exit 0
}
if (-not $Nas) { throw '-Nas に NAS の IP アドレスを指定してください' }
if ($problem) { throw "登録できません: $problem" }

$token = Get-MuseSdkToken
if (-not $User) { $User = Read-Host 'NAS の管理者のユーザー名' }
$secret = Read-Host 'NAS のパスワード(続けて ssh も同じものを聞きます)' -AsSecureString
$password = [Net.NetworkCredential]::new('', $secret).Password

# sudo のパスワードは標準入力の1行目で渡す。-k は、前回の認証が残っていてもその行を必ず読ませるため。
# 続く3つのファイルを一時フォルダに受け取って実行し、残りの標準入出力を登録のやり取りに使う
$mark = '=====' + [guid]::NewGuid().ToString('N')
$receive = 'umask 077; d=$(mktemp -d /tmp/voice.XXXXXX) || exit 1; for f in 1 2 3; do ' +
    "while IFS= read -r l && [ \`"`$l\`" != $mark ]; do printf \`"%s\n\`" \`"`$l\`"; done > `$d/`$f; done; " +
    'sh $d/1 $d/2 $d/3; r=$?; rm -rf $d; exit $r'
$remote = "if [ `$(id -u) = 0 ]; then read -r p; exec sh -c '$receive'; else exec sudo -k -S -p '' sh -c '$receive'; fi"

$info = New-Object Diagnostics.ProcessStartInfo 'ssh', "-T -o StrictHostKeyChecking=accept-new $User@$Nas `"$remote`""
$ok = Invoke-MusePairing $info $token -Done 'VOICE_OK' -Prepare {
    param($toNas)
    $toNas.WriteLine($password)
    foreach ($file in "$PSScriptRoot\setup-qnap.sh", "$PSScriptRoot\compose.yaml",
        "$(Split-Path $PSScriptRoot)\scripts\update-qnap.sh") {
        $toNas.WriteLine([IO.File]::ReadAllText($file).Replace("`r", '').TrimEnd("`n"))
        $toNas.WriteLine($mark)
    }
}
if (-not $ok) { throw '音声端末を入れられませんでした' }
Write-Host '「Hey Muse」と呼びかけてください'
