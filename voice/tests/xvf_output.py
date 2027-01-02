"""Windows で、reSpeaker XVF3800 の左右の出力に何を出すかを、読むか、一時的に変える。

  python xvf_output.py                 今の左右の出力を読む(音の種類と番号)
  python xvf_output.py 1 0 7 3         左を生のマイク0番(1 0)、右を音声認識用の出力(7 3)にする。数字は、左の2つ、右の2つ
保存はしないので、挿し直せば元に戻る。命令は Seeed の xvf_host.py の AUDIO_MGR_OP_L / AUDIO_MGR_OP_R と同じ。
Windows に最初から入っている WinUSB だけを使う。
"""
import ctypes
import sys
import time
import uuid
import winreg
from ctypes import wintypes as w

OUTPUTS, LEFT, RIGHT = 35, 15, 19
ENUM = r"SYSTEM\CurrentControlSet\Enum\USB"


class Setup(ctypes.Structure):
    _pack_ = 1
    _fields_ = [("type", ctypes.c_ubyte), ("request", ctypes.c_ubyte), ("value", w.WORD), ("index", w.WORD), ("length", w.WORD)]


def keys(path):
    with winreg.OpenKey(winreg.HKEY_LOCAL_MACHINE, path) as k:
        return [winreg.EnumKey(k, i) for i in range(winreg.QueryInfoKey(k)[0])]


def interface():
    """制御用の入口のパス"""
    cm = ctypes.WinDLL("cfgmgr32")
    for device in keys(ENUM):
        if not device.upper().startswith("VID_2886&PID_001A"):
            continue
        for instance in keys(rf"{ENUM}\{device}"):
            try:
                with winreg.OpenKey(winreg.HKEY_LOCAL_MACHINE, rf"{ENUM}\{device}\{instance}\Device Parameters") as k:
                    guids = winreg.QueryValueEx(k, "DeviceInterfaceGUIDs")[0]
            except OSError:
                continue
            for guid in guids:
                g = (ctypes.c_ubyte * 16).from_buffer_copy(uuid.UUID(guid).bytes_le)
                buf = ctypes.create_unicode_buffer(4096)
                if cm.CM_Get_Device_Interface_ListW(g, rf"USB\{device}\{instance}", buf, 4096, 0) == 0 and buf.value:
                    yield buf.value


class Xvf:
    def __init__(self):
        k, self.usb = ctypes.WinDLL("kernel32", use_last_error=True), ctypes.WinDLL("winusb", use_last_error=True)
        k.CreateFileW.restype = w.HANDLE
        k.CreateFileW.argtypes = [w.LPCWSTR, w.DWORD, w.DWORD, ctypes.c_void_p, w.DWORD, w.DWORD, w.HANDLE]
        self.usb.WinUsb_Initialize.argtypes = [w.HANDLE, ctypes.POINTER(ctypes.c_void_p)]
        self.usb.WinUsb_ControlTransfer.argtypes = [ctypes.c_void_p, Setup, ctypes.c_void_p, w.ULONG, ctypes.POINTER(w.ULONG), ctypes.c_void_p]
        for path in interface():
            file = k.CreateFileW(path, 0xC0000000, 3, None, 3, 0x40000000, None)
            self.handle = ctypes.c_void_p()
            if file != w.HANDLE(-1).value and self.usb.WinUsb_Initialize(file, ctypes.byref(self.handle)):
                try:
                    self.read(48, 0, 3)     # 版が読めれば、制御用の入口
                    return
                except OSError:
                    continue
        raise SystemExit("reSpeaker の制御用の入口が見つかりません")

    def transfer(self, kind, value, index, data):
        got = w.ULONG()
        if not self.usb.WinUsb_ControlTransfer(self.handle, Setup(kind, 0, value, index, len(data)), data, len(data), ctypes.byref(got), None):
            raise ctypes.WinError(ctypes.get_last_error())
        return bytes(data[:got.value])

    def read(self, group, command, count):
        for _ in range(100):
            r = self.transfer(0xC0, 0x80 | command, group, (ctypes.c_ubyte * (count + 1))())
            if r[0] == 0:
                return list(r[1:])
            if r[0] != 64:
                break
            time.sleep(.01)
        raise OSError(f"応答 {r[0]}")

    def write(self, group, command, values):
        self.transfer(0x40, command, group, (ctypes.c_ubyte * len(values))(*values))


if __name__ == "__main__":
    x, v = Xvf(), [int(a) for a in sys.argv[1:]]
    if v:
        x.write(OUTPUTS, LEFT, v[:2])
        x.write(OUTPUTS, RIGHT, v[2:4])
        time.sleep(.2)
    print("版", x.read(48, 0, 3), " 左", x.read(OUTPUTS, LEFT, 2), " 右", x.read(OUTPUTS, RIGHT, 2))
