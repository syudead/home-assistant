"""音声端末を Windows で動かす。Linux 用の SDK が使う機能を、Windows のもので補う。

  windows.py run | pair               terminal.py と同じ
  windows.py musegadget <引数>        SDK のコマンド
"""
import asyncio
import ctypes
import os
import ssl
import sys
import time
import types
import winsound
from pathlib import Path

HERE = Path(__file__).resolve().parent


class _Overlapped(ctypes.Structure):
    _fields_ = [("internal", ctypes.c_void_p), ("internal_high", ctypes.c_void_p),
                ("offset", ctypes.c_uint32), ("offset_high", ctypes.c_uint32), ("event", ctypes.c_void_p)]


def _flock(fd, operation):
    """fcntl.flock。中身の読み書きを妨げないように、ファイルの終わりよりずっと先の1バイトだけを使う。"""
    import msvcrt

    kernel = ctypes.WinDLL("kernel32", use_last_error=True)
    handle = ctypes.c_void_p(msvcrt.get_osfhandle(fd))
    where = _Overlapped(offset_high=0x40000000)
    if operation & 8:       # LOCK_UN
        kernel.UnlockFileEx(handle, 0, 1, 0, ctypes.byref(where))
        return
    flags = (2 if operation & 2 else 0) | (1 if operation & 4 else 0)       # 排他 / 待たない
    if not kernel.LockFileEx(handle, flags, 0, 1, 0, ctypes.byref(where)):
        error = ctypes.get_last_error()
        if error == 33:     # ERROR_LOCK_VIOLATION
            raise BlockingIOError("locked")
        raise ctypes.WinError(error)


def _install():
    sys.modules["fcntl"] = types.SimpleNamespace(flock=_flock, LOCK_SH=1, LOCK_EX=2, LOCK_NB=4, LOCK_UN=8)
    sys.modules["pwd"] = types.SimpleNamespace()
    os.O_NOFOLLOW = os.O_NONBLOCK = os.O_BINARY

    # 別のプロセスが読んでいる間は置き換えられないので、少し待ってやり直す。更新したトークンを失わないため
    replace = os.replace

    def patient_replace(source, target, **options):
        for _ in range(100):
            try:
                return replace(source, target, **options)
            except PermissionError:
                time.sleep(0.05)
        return replace(source, target, **options)

    os.replace = patient_replace

    # 止めるときは Ctrl+C か、ウィンドウを閉じる
    asyncio.BaseEventLoop.add_signal_handler = lambda self, *_: None
    asyncio.BaseEventLoop.remove_signal_handler = lambda self, *_: False

    from musegadget import config, tls

    config._sync_dir = lambda directory: None       # Windows ではフォルダを同期できない

    import certifi

    # Windows の証明書には、SDK が危険とみなして拒むものが含まれうるので、certifi のものだけを使う
    os.environ["SSL_CERT_FILE"] = certifi.where()
    os.environ["SSL_CERT_DIR"] = str(HERE / "none")
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    context.load_verify_locations(cafile=certifi.where())

    def client_context():
        problem = tls.trust_store_problem()
        if problem is not None:
            raise tls.TrustStoreError(problem)
        return context

    tls.client_context = client_context


def _microphone_present():
    import sounddevice

    # つないだばかりのマイクも見えるように、一覧を取り直す
    sounddevice._terminate()
    sounddevice._initialize()
    try:
        sounddevice.query_devices(kind="input")
        sounddevice.query_devices(kind="output")
    except (sounddevice.PortAudioError, ValueError):
        return False
    return True


def _play(wav):
    try:
        winsound.PlaySound(wav, winsound.SND_MEMORY)
    except RuntimeError:
        pass


_install()

if __name__ == "__main__":
    if sys.argv[1:2] == ["musegadget"]:
        from musegadget import cli

        sys.exit(cli.main(sys.argv[2:]))
    import terminal

    terminal.CHILD = [sys.executable, str(Path(__file__).resolve()), "musegadget"]
    terminal.MISSING = "マイクかスピーカーが見つかりません。Windows の「サウンド」の設定で確かめてください"
    terminal.card_present = _microphone_present
    terminal.play = _play
    terminal.reset_microphone = lambda: None
    try:
        terminal.main()
    except KeyboardInterrupt:
        print("止めました")
