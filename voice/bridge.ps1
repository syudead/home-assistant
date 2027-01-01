# Muse アプリへの登録に使う Bluetooth を、この PC で受け持つ部品。setup.ps1 と pc.ps1 が読み込む。
# Windows PowerShell 5.1 でだけ動く。

$source = @'
using System;
using System.IO;
using System.Threading;
using Windows.Devices.Bluetooth;
using Windows.Devices.Bluetooth.Advertisement;
using Windows.Devices.Bluetooth.GenericAttributeProfile;
using Windows.Foundation;
using Windows.Storage.Streams;

// 端末のプログラムと1行ずつやり取りし、その中身を Bluetooth でスマートフォンと受け渡しする。
public class MuseBridge
{
    static readonly Guid ServiceId = new Guid("7fdd3d1c-38ea-46cf-8b46-314ecf5f240c");
    static readonly Guid RxId = new Guid("4d593029-28a2-4a6e-a1f0-3c2d5e8f9b01");
    static readonly Guid TxId = new Guid("d75dc4ca-7b2b-4e9c-8f0a-1d2e3f4a5b6c");

    GattServiceProvider provider;
    GattLocalCharacteristic tx;
    TextWriter toDevice;
    Timer watch, late;
    BluetoothLEAdvertisementPublisher mark;
    volatile bool closed;
    readonly object gate = new object();

    static T Wait<T>(IAsyncOperation<T> operation)
    {
        // AsTask は Windows SDK を入れた PC でしか組み立てられないので、終わるのを見て待つ
        while (operation.Status == AsyncStatus.Started) Thread.Sleep(2);
        return operation.GetResults();
    }

    void Say(string line)
    {
        lock (gate) { toDevice.WriteLine(line); toDevice.Flush(); }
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
        toDevice = output;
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

    bool Started { get { return provider.AdvertisementStatus == GattServiceProviderAdvertisementStatus.Started; } }

    public void Advertise()
    {
        var options = new GattServiceProviderAdvertisingParameters();
        options.IsConnectable = true;
        options.IsDiscoverable = true;
        provider.StartAdvertising(options);
        // 始まった直後に一度止まることがあるので、3秒続いたら始まったとみなす。止まったままなら、スマートフォンからは見えない
        int steady = 0;
        for (int i = 0; i < 150 && steady < 30; i++) { Thread.Sleep(100); steady = Started ? steady + 1 : 0; }
        if (steady < 30) throw new Exception("Bluetooth で発信できません: " + provider.AdvertisementStatus);
        watch = new Timer(delegate
        {
            if (closed || Started || tx.SubscribedClients.Count > 0) return;
            Console.WriteLine("Bluetooth の発信が止まったので、やり直します: " + provider.AdvertisementStatus);
            try { provider.StartAdvertising(options); }
            catch (Exception e) { Console.WriteLine("発信をやり直せません: " + e.Message); }
        }, null, 3000, 3000);
        // SDK の端末は「未登録」の印も発信する。Windows では同じ発信に入れられないので、1分たってもつながらなければ、別に出してみる
        late = new Timer(delegate
        {
            if (closed || tx.SubscribedClients.Count > 0) return;
            try
            {
                var flag = new DataWriter();
                flag.WriteByte(0);
                mark = new BluetoothLEAdvertisementPublisher();
                mark.Advertisement.ManufacturerData.Add(new BluetoothLEManufacturerData(0xFFFF, flag.DetachBuffer()));
                mark.Start();
                Console.WriteLine("「未登録」の印も発信しています。そのまま端末の追加の画面を見ていてください");
            }
            catch (Exception e) { Console.WriteLine("「未登録」の印を発信できません: " + e.Message); }
        }, null, 60000, Timeout.Infinite);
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
        if (closed) return;     // 登録できたときは2度呼ばれる
        closed = true;
        if (watch != null) watch.Dispose();
        if (late != null) late.Dispose();
        // 発信していないときに止めようとすると、例外になる
        try { if (mark != null) mark.Stop(); } catch (Exception) { }
        try { if (provider != null) provider.StopAdvertising(); } catch (Exception) { }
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

# 端末のプログラムを起動し、登録が終わるまでスマートフォンとの間を中継する。
# Prepare には、先に送るものがあれば書く。Check は、発信を始めたあと、案内を出す前に呼ぶ。Done の行が来たら成功とする。
function Invoke-MusePairing {
    param([Diagnostics.ProcessStartInfo]$Info, [string]$Token, [string]$Done, [scriptblock]$Prepare, [scriptblock]$Check)
    $utf8 = [Text.UTF8Encoding]::new($false)
    $Info.UseShellExecute = $false
    $Info.RedirectStandardInput = $true
    $Info.RedirectStandardOutput = $true
    $Info.StandardOutputEncoding = $utf8
    $bridge = New-Object MuseBridge
    $device = [Diagnostics.Process]::Start($Info)
    $ok = $false
    try {
        $toDevice = New-Object IO.StreamWriter $device.StandardInput.BaseStream, $utf8
        $toDevice.NewLine = "`n"
        if ($Prepare) { & $Prepare $toDevice }
        $toDevice.Flush()
        $bridge.Open($toDevice)
        while ($null -ne ($line = $device.StandardOutput.ReadLine())) {
            if ($line -ceq $Done) { $ok = $true; continue }
            $kind, $value = $line -split ' ', 2
            switch -CaseSensitive ($kind) {
                'token?' { $toDevice.WriteLine($Token); $toDevice.Flush() }
                'name' {
                    $bridge.Advertise()
                    if ($Check) { & $Check }
                    Write-Host "Muse アプリで端末の追加を開き、$value(または $env:COMPUTERNAME)を選んでください(10分以内)"
                }
                'tx' { $bridge.Notify($value) }
                'disconnect' { }   # アプリが自分で切る
                'result' { $bridge.Close(); Write-Host "登録: $value" }
                default { Write-Host $line }
            }
        }
        $device.WaitForExit()
    } finally {
        $bridge.Close()
        if (-not $device.HasExited) { $device.Kill() }
    }
    $ok
}
