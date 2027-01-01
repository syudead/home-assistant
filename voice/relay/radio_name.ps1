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

$changed = $false
try {
    $device = Get-PnpDevice -Class Bluetooth -PresentOnly | Where-Object {
        $_.Status -eq 'OK' -and (Get-CimInstance Win32_PnPEntity -Filter "DeviceID='$($_.InstanceId -replace '\\', '\\')'").Service -eq 'BTHUSB'
    } | Select-Object -First 1
    if (-not $device) { throw 'Bluetooth の無線機が見つかりません' }
    $key = "HKLM:\SYSTEM\CurrentControlSet\Enum\$($device.InstanceId)\Device Parameters"
    $before = (Get-ItemProperty -LiteralPath $key).'Local Name'
    $old = [Radio]::Name()
    Say "before: $old"
    $changed = $true
    Set-ItemProperty -LiteralPath $key -Name 'Local Name' -Type Binary -Value ([Text.Encoding]::UTF8.GetBytes($Name))
    if (-not (Restart-Radio { param($now) $now -eq $Name })) { throw "名前が変わりません(いまは $([Radio]::Name()))" }
    Say 'READY'
    Wait-Process -Id $For -ErrorAction SilentlyContinue
} catch {
    Say "FAILED $($_.Exception.Message)"
} finally {
    if ($changed) {
        if ($null -eq $before) { Remove-ItemProperty -LiteralPath $key -Name 'Local Name' }
        else { Set-ItemProperty -LiteralPath $key -Name 'Local Name' -Type Binary -Value $before }
        if (Restart-Radio { param($now) $now -ne $Name }) { Say "restored: $([Radio]::Name())" } else { Say 'NOT RESTORED' }
    }
}
