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

$source = @'
using System;
using System.IO;
using System.Threading;
using Windows.Devices.Bluetooth;
using Windows.Devices.Bluetooth.GenericAttributeProfile;
using Windows.Foundation;
using Windows.Storage.Streams;

// NAS のコンテナと1行ずつやり取りし、その中身を Bluetooth でスマートフォンと受け渡しする。
public class MuseBridge
{
    static readonly Guid ServiceId = new Guid("7fdd3d1c-38ea-46cf-8b46-314ecf5f240c");
    static readonly Guid RxId = new Guid("4d593029-28a2-4a6e-a1f0-3c2d5e8f9b01");
    static readonly Guid TxId = new Guid("d75dc4ca-7b2b-4e9c-8f0a-1d2e3f4a5b6c");

    GattServiceProvider provider;
    GattLocalCharacteristic tx;
    TextWriter toNas;
    readonly object gate = new object();

    static T Wait<T>(IAsyncOperation<T> operation)
    {
        // AsTask は Windows SDK を入れた PC でしか組み立てられないので、終わるのを見て待つ
        while (operation.Status == AsyncStatus.Started) Thread.Sleep(2);
        return operation.GetResults();
    }

    void Say(string line)
    {
        lock (gate) { toNas.WriteLine(line); toNas.Flush(); }
    }

    // この PC で Bluetooth の端末役ができなければ、その理由を返す
    public static string Problem()
    {
        BluetoothAdapter adapter = Wait(BluetoothAdapter.GetDefaultAsync());
        if (adapter == null) return "この PC に Bluetooth がありません";
        if (!adapter.IsPeripheralRoleSupported) return "この PC の Bluetooth は端末役に対応していません";
        return null;
    }

    public void Open(TextWriter output)
    {
        toNas = output;
        GattServiceProviderResult made = Wait(GattServiceProvider.CreateAsync(ServiceId));
        if (made.Error != BluetoothError.Success)
            throw new Exception("Bluetooth を使えません: " + made.Error);
        provider = made.ServiceProvider;

        var rxOptions = new GattLocalCharacteristicParameters();
        rxOptions.CharacteristicProperties =
            GattCharacteristicProperties.Write | GattCharacteristicProperties.WriteWithoutResponse;
        rxOptions.WriteProtectionLevel = GattProtectionLevel.Plain;
        GattLocalCharacteristicResult rx = Wait(provider.Service.CreateCharacteristicAsync(RxId, rxOptions));
        if (rx.Error != BluetoothError.Success) throw new Exception("受信の準備に失敗しました: " + rx.Error);
        rx.Characteristic.WriteRequested += OnWrite;

        var txOptions = new GattLocalCharacteristicParameters();
        txOptions.CharacteristicProperties = GattCharacteristicProperties.Read | GattCharacteristicProperties.Notify;
        txOptions.ReadProtectionLevel = GattProtectionLevel.Plain;
        GattLocalCharacteristicResult sent = Wait(provider.Service.CreateCharacteristicAsync(TxId, txOptions));
        if (sent.Error != BluetoothError.Success) throw new Exception("送信の準備に失敗しました: " + sent.Error);
        tx = sent.Characteristic;
        tx.SubscribedClientsChanged += OnSubscribers;
    }

    public void Advertise()
    {
        var options = new GattServiceProviderAdvertisingParameters();
        options.IsConnectable = true;
        options.IsDiscoverable = true;
        provider.StartAdvertising(options);
    }

    void OnWrite(GattLocalCharacteristic sender, GattWriteRequestedEventArgs args)
    {
        Deferral deferral = args.GetDeferral();
        try
        {
            GattWriteRequest request = Wait(args.GetRequestAsync());
            if (request == null) return;
            var data = new byte[request.Value.Length];
            DataReader.FromBuffer(request.Value).ReadBytes(data);
            Say("rx " + BitConverter.ToString(data).Replace("-", "").ToLowerInvariant());
            if (request.Option == GattWriteOption.WriteWithResponse) request.Respond();
        }
        catch (Exception e) { Console.Error.WriteLine("Bluetooth の受信に失敗しました: " + e.Message); }
        finally { deferral.Complete(); }
    }

    void OnSubscribers(GattLocalCharacteristic sender, object args)
    {
        var clients = sender.SubscribedClients;
        if (clients.Count == 0) { Say("gone"); return; }
        Say("mtu " + clients[0].Session.MaxPduSize);
        Console.WriteLine("スマートフォンとつながりました");
    }

    public void Notify(string hex)
    {
        var data = new byte[hex.Length / 2];
        for (int i = 0; i < data.Length; i++) data[i] = Convert.ToByte(hex.Substring(i * 2, 2), 16);
        var writer = new DataWriter();
        writer.WriteBytes(data);
        Wait(tx.NotifyValueAsync(writer.DetachBuffer()));
    }

    public void Close()
    {
        if (provider != null) provider.StopAdvertising();
    }
}
'@

$metadata = "$env:WINDIR\System32\WinMetadata"
$framework = [Runtime.InteropServices.RuntimeEnvironment]::GetRuntimeDirectory()
# winmd は -ReferencedAssemblies では渡せない(Add-Type が読み込もうとして失敗する)
$compiler = New-Object CodeDom.Compiler.CompilerParameters
$compiler.GenerateInMemory = $true
$compiler.ReferencedAssemblies.AddRange(@(
    'System.dll', 'System.Core.dll'
    "$metadata\Windows.Foundation.winmd", "$metadata\Windows.Devices.winmd", "$metadata\Windows.Storage.winmd"
    "$framework\System.Runtime.WindowsRuntime.dll", "$framework\System.Runtime.InteropServices.WindowsRuntime.dll"
    "$framework\System.Runtime.dll", "$framework\System.Threading.Tasks.dll"
))
Add-Type -TypeDefinition $source -CompilerParameters $compiler
$problem = [MuseBridge]::Problem()
if ($CheckOnly) {
    if ($problem) { Write-Host "BRIDGE_OK: 部品は動きます。ただし、$problem" } else { Write-Host 'BRIDGE_OK: 登録に使えます' }
    exit 0
}
if (-not $Nas) { throw '-Nas に NAS の IP アドレスを指定してください' }
if ($problem) { throw "登録できません: $problem" }

$token = [Environment]::GetEnvironmentVariable('MUSE_SDK_TOKEN', 'User')
if ($token -notmatch '^mgst_[A-Za-z0-9_-]{43}$') {
    throw 'ユーザー環境変数 MUSE_SDK_TOKEN に、https://gadgets.muse.ai/settings/sdk-tokens で発行したトークンを設定してください'
}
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
$info.UseShellExecute = $false
$info.RedirectStandardInput = $true
$info.RedirectStandardOutput = $true
$info.StandardOutputEncoding = [Text.UTF8Encoding]::new($false)
$bridge = New-Object MuseBridge
$ssh = [Diagnostics.Process]::Start($info)
$ok = $false
try {
    $toNas = New-Object IO.StreamWriter $ssh.StandardInput.BaseStream, ([Text.UTF8Encoding]::new($false))
    $toNas.NewLine = "`n"
    $toNas.WriteLine($password)
    foreach ($file in "$PSScriptRoot\setup-qnap.sh", "$PSScriptRoot\compose.yaml",
        "$(Split-Path $PSScriptRoot)\scripts\update-qnap.sh") {
        $toNas.WriteLine([IO.File]::ReadAllText($file).Replace("`r", '').TrimEnd("`n"))
        $toNas.WriteLine($mark)
    }
    $toNas.Flush()
    $bridge.Open($toNas)
    while ($null -ne ($line = $ssh.StandardOutput.ReadLine())) {
        $kind, $value = $line -split ' ', 2
        switch -CaseSensitive ($kind) {
            'token?' { $toNas.WriteLine($token); $toNas.Flush() }
            'name' {
                $bridge.Advertise()
                Write-Host "Muse アプリで端末の追加を開き、$value(または $env:COMPUTERNAME)を選んでください(10分以内)"
            }
            'tx' { $bridge.Notify($value) }
            'disconnect' { }   # アプリが自分で切る
            'result' { $bridge.Close(); Write-Host "登録: $value" }
            'VOICE_OK' { $ok = $true }
            default { Write-Host $line }
        }
    }
    $ssh.WaitForExit()
} finally {
    $bridge.Close()
    if (-not $ssh.HasExited) { $ssh.Kill() }
}
if (-not $ok) { throw '音声端末を入れられませんでした' }
Write-Host '「Hey Muse」と呼びかけてください'
