# reSpeaker をつないだ Raspberry Pi に音声端末を入れ、Muse アプリに登録する。更新もこれで行う。
# SDK トークンはユーザー環境変数 MUSE_SDK_TOKEN から読み、SSH で送る。画面や引数には出さない。
param(
    [Parameter(Mandatory)][string]$Pi,   # 例: syu@voice.local
    [switch]$PackOnly                    # 送るものを voice.tar に書き出すだけ(テスト用)
)
$ErrorActionPreference = 'Stop'
$tar = [IO.Path]::GetTempFileName()
try {
    & "$env:SystemRoot\System32\tar.exe" -cf $tar -C $PSScriptRoot install.sh asound.conf voice-terminal.service respeaker.rules -C (Split-Path $PSScriptRoot) terminal.py
    if ($LASTEXITCODE) { throw '送るものをまとめられませんでした' }
    if ($PackOnly) { Copy-Item $tar voice.tar; exit 0 }

    $token = [Environment]::GetEnvironmentVariable('MUSE_SDK_TOKEN', 'User')
    if ($token -cnotmatch '^mgst_[A-Za-z0-9_-]{43}$') {
        throw 'ユーザー環境変数 MUSE_SDK_TOKEN に、https://gadgets.muse.ai/settings/sdk-tokens で発行したトークンを設定してください'
    }
    # 標準入力の1行目がトークン、残りが送るファイル
    $receive = 'umask 077; rm -rf voice-setup; mkdir voice-setup; cd voice-setup; IFS= read -r t; echo $t > token; tar -xf -'
    $info = New-Object Diagnostics.ProcessStartInfo 'ssh', "-T -o StrictHostKeyChecking=accept-new $Pi `"$receive`""
    $info.UseShellExecute = $false
    $info.RedirectStandardInput = $true
    $ssh = [Diagnostics.Process]::Start($info)
    $to = $ssh.StandardInput.BaseStream
    $line = [Text.Encoding]::ASCII.GetBytes("$token`n")
    $to.Write($line, 0, $line.Length)
    $files = [IO.File]::ReadAllBytes($tar)
    $to.Write($files, 0, $files.Length)
    $to.Close()
    $ssh.WaitForExit()
    if ($ssh.ExitCode) { throw 'Raspberry Pi にファイルを送れませんでした' }
} finally { Remove-Item $tar }

ssh -t $Pi 'sudo bash voice-setup/install.sh; r=$?; rm -rf voice-setup; exit $r'
if ($LASTEXITCODE) { throw '音声端末を入れられませんでした' }
