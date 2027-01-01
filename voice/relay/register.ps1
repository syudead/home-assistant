# iPad の画面の声を、Muse に登録する。この PC の Bluetooth で登録し、HTTPS で home-assistant に移す。NAS へのログインは要らない。
# SDK トークンはユーザー環境変数 MUSE_SDK_TOKEN から読み、画面や引数には出さない。
param(
    [Parameter(Mandatory)][ValidatePattern('^https://[A-Za-z0-9.-]+(:\d+)?/?$')]
    [string]$Site       # home-assistant を開くときの HTTPS のアドレス
)
$ErrorActionPreference = 'Stop'
if ($PSVersionTable.PSVersion.Major -gt 5) {        # Bluetooth の API は、標準の Windows PowerShell からしか使えない
    powershell.exe -NoProfile -ExecutionPolicy Bypass -File $PSCommandPath -Site $Site
    exit $LASTEXITCODE
}
$voice = Split-Path $PSScriptRoot
& powershell.exe -NoProfile -ExecutionPolicy Bypass -File "$voice\pc.ps1" -PrepareOnly
if ($LASTEXITCODE) { throw '登録に使うものを用意できませんでした' }
. "$voice\common.ps1"
. "$voice\bridge.ps1"

# PC の音声端末(pc.ps1)の登録とは別にする。移し終えたら消す
$state = "$root\panel-state"
$env:MUSEGADGET_STATE_DIR = $state
$env:VOICE_NAME = '家の画面'
if (-not (Test-Path "$state\pairing.json")) {
    $token = Get-MuseSdkToken
    $problem = [MuseBridge]::Problem()
    if ($problem) { throw "登録できません: $problem" }
    # 前回の登録が残っていると、発信が重なって失敗し、名前も途中で戻される
    function Test-Radio {
        $running = $null
        try { [Threading.Mutex]::TryOpenExisting('Global\HomeAssistantVoiceRadio', [ref]$running) } catch { $true }   # 管理者のものは開けないが、ある
        if ($running) { $running.Dispose() }
    }
    for ($i = 0; $i -lt 30 -and (Test-Radio); $i++) { Start-Sleep 1 }
    if ($i -eq 30) { throw '前回の登録のウィンドウを閉じてから、もう一度実行してください' }
    # 端末の名前で発信する。無線機の名前を変えるので、ここだけ管理者の許可が要る
    $name = & $python -c "import sys; sys.path.insert(0, sys.argv[1]); import windows; from musegadget import identity; print(identity.load_or_create().ble_name)" $voice
    if ($LASTEXITCODE -or $name -cnotmatch '^MuseGadget[0-9A-F]{6}$') { throw '端末の名前を決められませんでした' }
    $log = "$root\radio-name.log"
    Set-Content $log '' -NoNewline
    Write-Host 'Bluetooth の名前を登録の間だけ変えます。管理者の許可を求められたら「はい」を押してください(Bluetooth が数秒切れます)'
    Start-Process powershell.exe -Verb RunAs -WindowStyle Hidden -ArgumentList '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File',
        "`"$PSScriptRoot\radio_name.ps1`"", '-Name', $name, '-For', $PID, '-Log', "`"$log`""
    # Get-Content -Raw は空のファイルに何も返さず、-notmatch が成り立たなくなる。書き込みの邪魔もしないように開く
    function Read-Log {
        $file = New-Object IO.StreamReader ([IO.File]::Open($log, 'Open', 'Read', 'ReadWrite'))
        try { $file.ReadToEnd() } finally { $file.Dispose() }
    }
    for ($i = 0; $i -lt 90 -and (Read-Log) -notmatch 'READY|FAILED'; $i++) { Start-Sleep 1 }
    if ((Read-Log) -notmatch 'READY') { throw "Bluetooth の名前を変えられませんでした: $(Read-Log)" }
    $info = New-Object Diagnostics.ProcessStartInfo $python, "`"$voice\windows.py`" pair"
    if (-not (Invoke-MusePairing $info $token -Done 'result paired' -Prepare { param($to) $to.WriteLine($token) } -Check {
        [IO.File]::AppendAllText($log, "CHECK`n")
        for ($i = 0; $i -lt 30 -and (Read-Log) -notmatch 'ADVERTISED'; $i++) { Start-Sleep 1 }
        $sent = [regex]::Match((Read-Log), 'ADVERTISED.*').Value
        Write-Host "発信の確認: $sent"
        # 片方だけ見つかったなら、記録は読めていて、もう片方が足りない
        if ($sent -match 'name=False service=True|name=True service=False') {
            throw '発信の中身が足りず、Muse アプリには出ません。スマホの操作は要りません。このウィンドウはこのままにしてください'
        }
    })) {
        throw '登録できませんでした。もう一度実行してください'
    }
}
# トークンは使うたびに新しくなるので、渡したあとは、この PC に残さない
& $python "$PSScriptRoot\register.py" $state $Site.TrimEnd('/') | ForEach-Object {
    if ($_ -eq 'MOVED') { Remove-Item $state -Recurse -Force }
    Write-Host $_
}
if ($LASTEXITCODE) { throw '最後まで確かめられませんでした。上の表示を見てください' }
Write-Host "できました。iPad では $($Site.TrimEnd('/'))/panel/ を開いてください"
