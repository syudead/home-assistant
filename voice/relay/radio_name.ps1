# PC の Bluetooth が電波に載せる名前を、登録の間だけ変える。register.ps1 が管理者権限で動かす。
# Muse アプリは「MuseGadget」で始まる名前の端末だけを一覧に出すが、Windows は PC の名前で発信し、プログラムからは変えられない。
# デバイス マネージャーで無線機の名前を変えるのと同じ場所を書き換え、register.ps1 が終わったら、落ちたときも含めて元に戻す。
param(
    [Parameter(Mandatory)][ValidatePattern('^MuseGadget[0-9A-F]{6}$')][string]$Name,
    [Parameter(Mandatory)][int]$For,        # この番号のプロセスが終わるまで
    [Parameter(Mandatory)][string]$Log
)
$ErrorActionPreference = 'Stop'

Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class Radio
{
    [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
    struct Info
    {
        public int Size; public long Address;
        [MarshalAs(UnmanagedType.ByValTStr, SizeConst = 248)] public string Name;
        public uint Class; public ushort Sub, Maker;
    }
    [DllImport("bthprops.cpl", SetLastError = true)] static extern IntPtr BluetoothFindFirstRadio(ref int size, out IntPtr radio);
    [DllImport("bthprops.cpl")] static extern bool BluetoothFindRadioClose(IntPtr find);
    [DllImport("bthprops.cpl", CharSet = CharSet.Unicode)] static extern int BluetoothGetRadioInfo(IntPtr radio, ref Info info);
    [DllImport("kernel32.dll")] static extern bool CloseHandle(IntPtr handle);

    // いまの無線機の名前。無線機が切れていれば null
    public static string Name()
    {
        int size = 4;       // BLUETOOTH_FIND_RADIO_PARAMS は、この大きさだけを持つ
        IntPtr radio, find = BluetoothFindFirstRadio(ref size, out radio);
        if (find == IntPtr.Zero) return null;
        try
        {
            var info = new Info();
            info.Size = Marshal.SizeOf(typeof(Info));
            return BluetoothGetRadioInfo(radio, ref info) == 0 ? info.Name : null;
        }
        finally { CloseHandle(radio); BluetoothFindRadioClose(find); }
    }
}
'@

function Say([string]$Line) { [IO.File]::AppendAllText($Log, "$Line`n") }

function Read-Log {     # register.ps1 の書き込みの邪魔をしないように開く
    $file = New-Object IO.StreamReader ([IO.File]::Open($Log, 'Open', 'Read', 'ReadWrite'))
    try { $file.ReadToEnd() } finally { $file.Dispose() }
}

function Wait-Name([scriptblock]$Is, [int]$Seconds) {
    for ($i = 0; $i -lt $Seconds * 2; $i++) {
        $now = [Radio]::Name()
        if ($now -and (& $Is $now)) { return $true }
        Start-Sleep -Milliseconds 500
    }
    $false
}

# 書き換えた名前は、無線機を動かし直すと使われる
function Restart-Radio([scriptblock]$Is) {
    $out = & pnputil.exe /restart-device $device.InstanceId 2>&1 | Out-String
    if (Wait-Name $Is 15) { return $true }
    Say "restart: $($out.Trim() -replace '\s+', ' ')"
    Disable-PnpDevice -InstanceId $device.InstanceId -Confirm:$false
    Enable-PnpDevice -InstanceId $device.InstanceId -Confirm:$false
    Wait-Name $Is 15
}

# Windows が無線機に渡した命令の記録。発信の中身は、ここでしか確かめられない
$trace = 'HomeAssistantVoiceRadio'
function Start-Trace([string]$File) {
    # 前回の記録が残っていると始められず、古い中身を読んでしまう
    try { & logman.exe stop $trace -ets | Out-Null } catch { }
    Remove-Item $File -Force -ErrorAction SilentlyContinue
    & logman.exe start $trace -ets -ow -o $File -p '{8a1f9517-3a8c-4a9e-a018-4f17a200f277}' 0xffffffffffffffff 0xff -bs 64 -nb 16 64 -f bincirc -max 16 | Out-Null
    if ($LASTEXITCODE) { Say "trace: logman $LASTEXITCODE" }
}

# 発信か、その応答の中身を設定する命令(0x2008 0x2009 0x2037 0x2038)に、名前とサービスが入っているか
function Get-Advertised([string]$File, [string]$Name) {
    $latin = [Text.Encoding]::GetEncoding(28591)
    $text = $latin.GetString([IO.File]::ReadAllBytes($File))
    $set = '[\x08\x09\x37\x38]\x20[\x01-\xff]'
    $service = '\x0c\x24\x5f\xcf\x4e\x31\x46\x8b\xcf\x46\xea\x38\x1c\x3d\xdd\x7f'
    $one = [Text.RegularExpressions.RegexOptions]::Singleline
    $named = [regex]::IsMatch($text, "$set.{0,40}?\x11\x09$Name", $one)
    $served = [regex]::IsMatch($text, "$set.{0,40}?\x11[\x06\x07]$service", $one)
    "ADVERTISED name=$named service=$served bytes=$($text.Length)"
    # 合わなかったときに見るため、命令そのものも少し残す
    [regex]::Matches($text, "$set.{0,40}?(?:$service|MuseGadget).{0,20}", $one) | Select-Object -First 6 | ForEach-Object {
        'hci ' + [BitConverter]::ToString($latin.GetBytes($_.Value))
    }
}

$changed = $false
$running = New-Object Threading.Mutex $false, 'Global\HomeAssistantVoiceRadio'     # register.ps1 が、終わったかを見る
try {
    $device = Get-PnpDevice -Class Bluetooth -PresentOnly | Where-Object {
        $_.Status -eq 'OK' -and (Get-CimInstance Win32_PnPEntity -Filter "DeviceID='$($_.InstanceId -replace '\\', '\\')'").Service -eq 'BTHUSB'
    } | Select-Object -First 1
    if (-not $device) { throw 'Bluetooth の無線機が見つかりません' }
    $key = "HKLM:\SYSTEM\CurrentControlSet\Enum\$($device.InstanceId)\Device Parameters"
    $before = (Get-ItemProperty -LiteralPath $key).'Local Name'
    # 前回、PC の電源が切れて戻せなかった名前は、元の名前とみなさない
    if ($before -and [Text.Encoding]::UTF8.GetString($before) -like 'MuseGadget*') { $before = $null }
    $old = [Radio]::Name()
    Say "before: $old"
    $changed = $true
    Set-ItemProperty -LiteralPath $key -Name 'Local Name' -Type Binary -Value ([Text.Encoding]::UTF8.GetBytes($Name))
    if (-not (Restart-Radio { param($now) $now -eq $Name })) { throw "名前が変わりません(いまは $([Radio]::Name()))" }
    Start-Trace "$Log.1.etl"
    Say 'READY'
    while ((Get-Process -Id $For -ErrorAction SilentlyContinue) -and (Read-Log) -notmatch 'CHECK') { Start-Sleep -Milliseconds 500 }
    & logman.exe stop $trace -ets | Out-Null
    try { Get-Advertised "$Log.1.etl" $Name | ForEach-Object { Say $_ } } catch { Say "ADVERTISED unknown: $($_.Exception.Message)" }
    Start-Trace "$Log.2.etl"    # スマートフォンがつなぎに来たかを、あとで見られるようにする
    Wait-Process -Id $For -ErrorAction SilentlyContinue
} catch {
    Say "FAILED $($_.Exception.Message)"
} finally {
    try { & logman.exe stop $trace -ets | Out-Null } catch { }      # ここで止まると、名前を戻せない
    if ($changed) {
        if ($null -eq $before) { Remove-ItemProperty -LiteralPath $key -Name 'Local Name' }
        else { Set-ItemProperty -LiteralPath $key -Name 'Local Name' -Type Binary -Value $before }
        if (Restart-Radio { param($now) $now -ne $Name }) { Say "restored: $([Radio]::Name())" } else { Say 'NOT RESTORED' }
    }
}
$running.Dispose()
