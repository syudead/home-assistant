"""SenseCAP Watcher に音声端末のファームウェアを書き込む。flash.ps1 から動かす。

  flash.py install <ファームウェアの zip> <退避先のフォルダ>   SDK トークンは標準入力の1行目で渡す
  flash.py restore <退避先のフォルダ>                          工場出荷時のデータを書き戻す
  flash.py esptool <esptool の引数>

どれも、最後に --port <ポート> を付けると、ポートを自分で選べる。
"""
import json
import os
import re
import subprocess
import sys
import tempfile
import time
import zipfile
from pathlib import Path

import serial
from serial.tools import list_ports

BAUD = 115200                 # これより速いと、Watcher の USB の部品(CH342)で中身が化けることがある
CHUNK = 32
BRIDGE = (0x1A86, 0x55D2)     # CH342
# 個体ごとの工場出荷時のデータ。SDK のファームウェアは、同じ場所に自分のデータを置く
FACTORY, FACTORY_SIZE = 0x9000, 0x32000
TABLE = 0x10000               # SDK のファームウェアの区画の表
NVS, NVS_SIZE = 0x11000, 0xC000


class Failed(Exception):
    pass


def slow_down():
    """CH342 は、まとめて送ると取りこぼす。SDK の paced_esptool.py と同じように、少しずつ送る。"""
    write = serial.Serial.write

    def paced(self, data):
        data, sent = bytes(data), 0
        for i in range(0, len(data), CHUNK):
            sent += write(self, data[i:i + CHUNK])
            self.flush()
            time.sleep(len(data[i:i + CHUNK]) * 10 / self.baudrate)
        return sent

    serial.Serial.write = paced


def find_port():
    """Watcher のポートは2つ見える。先のものはカメラのチップなので、後のものを使う。"""
    found = [p for p in list_ports.comports() if (p.vid, p.pid) == BRIDGE]
    if not found:
        raise Failed("Watcher が見つかりません。付属のケーブルで、底面の USB 端子と PC をつないでください")
    units = {(p.location or p.device).split(":")[0] for p in found}
    if len(found) != 2 or len(units) != 1:
        listed = ", ".join(f"{p.device}({p.location})" for p in found)
        raise Failed(f"Watcher のポートを1つに決められません: {listed}")
    if not all(re.search(r":.*\d$", p.location or "") for p in found):
        raise Failed("Watcher のポートの順番がわかりません。--port で指定してください")
    return max(found, key=lambda p: p.location).device


def esptool(port, *args, before="default-reset", after="no-reset"):
    command = [sys.executable, __file__, "esptool", "--chip", "esp32s3", "--port", port, "--baud", str(BAUD),
               "--before", before, "--after", after, *map(str, args)]
    out = []
    with subprocess.Popen(command, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
                          encoding="utf-8", errors="replace") as child:
        for line in child.stdout:
            out.append(line)
            print("  " + line.rstrip(), flush=True)
    if child.returncode:
        raise Failed("端末とのやり取りに失敗しました。電源を切らずに、もう一度実行してください")
    return "".join(out)


def save_factory_data(port, folder):
    """工場出荷時のデータを退避する。戻り値は、まだ Muse のファームウェアが入っていないか。"""
    mac = re.search(r"^MAC:\s*([0-9a-f:]{17})", esptool(port, "read-mac"), re.M | re.I)
    if not mac:
        raise Failed("端末の番号を読めませんでした")
    saved = folder / f"watcher-factory-{mac[1].replace(':', '').lower()}.bin"
    with tempfile.TemporaryDirectory(dir=folder) as work:
        now = Path(work) / "now.bin"
        esptool(port, "read-flash", hex(FACTORY), hex(FACTORY_SIZE), now)
        data = now.read_bytes()
        if len(data) != FACTORY_SIZE:
            raise Failed("工場出荷時のデータを最後まで読めませんでした")
        fresh = data[TABLE - FACTORY:][:2] != b"\xaa\x50"
        if saved.exists():
            return fresh
        if not fresh:
            print("この端末には、もう Muse のファームウェアが入っています。工場出荷時のデータは退避できません")
            return False
        os.replace(now, saved)
    print(f"工場出荷時のデータを退避しました: {saved}")
    return True


def write_firmware(port, firmware, fresh):
    with tempfile.TemporaryDirectory() as work:
        with zipfile.ZipFile(firmware) as z:
            z.extractall(work)
        parts = json.loads((Path(work) / "parts.json").read_text())
        if fresh:
            # 工場出荷時のデータを、Muse の設定として読ませない
            esptool(port, "erase-region", hex(NVS), hex(NVS_SIZE))
        args = [a for offset, name in parts for a in (offset, Path(work) / name)]
        out = esptool(port, "write-flash", *args)
        if out.count("Hash of data verified") != len(parts):
            raise Failed("書き込んだ中身を確かめられませんでした。電源を切らずに、もう一度実行してください")


def restart(port):
    try:
        esptool(port, "read-mac", before="no-reset", after="watchdog-reset")
    except Failed:
        esptool(port, "read-mac", after="watchdog-reset")


NO_ANSWER = "端末から応答がありません。上の角のホイールを長押しして電源を入れ直し、もう一度実行してください"


def say(port, line, wanted, refused=None, seconds=60, silent=NO_ANSWER):
    """1行送り、期待する応答が来るまで3秒ごとに送り直す。"""
    console = serial.serial_for_url(port, BAUD, timeout=0.2, do_not_open=True)
    console.dtr = console.rts = False       # 制御線を動かすと、端末がリセットされる
    console.open()
    text, next_send, deadline = "", 0, time.monotonic() + seconds
    try:
        while time.monotonic() < deadline:
            if time.monotonic() >= next_send:
                console.write(f"\n>{line}\n".encode())
                next_send = time.monotonic() + 3
            text = (text + console.read(4096).decode("utf-8", "replace"))[-20000:]
            if re.search(wanted, text):
                return
            if refused and (no := re.search(refused, text)):
                raise Failed(f"端末が拒否しました: {no[0]}")
    finally:
        console.close()
    raise Failed(silent)


def install(firmware, folder, port):
    token = sys.stdin.readline().strip().lstrip("\ufeff")
    if not re.fullmatch(r"mgst_[A-Za-z0-9_-]{43}", token):
        raise Failed("SDK トークンの形ではありません")
    print("1/3 工場出荷時のデータを確かめています", flush=True)
    fresh = save_factory_data(port, folder)
    print("2/3 書き込んでいます。終わるまで、ケーブルを抜かないでください", flush=True)
    write_firmware(port, firmware, fresh)
    restart(port)
    print("3/3 SDK トークンを入れています", flush=True)
    say(port, "sdk_token=" + token, r"@sdk_token ok", r"@sdk_token error \S+")
    time.sleep(3)             # トークンを保存した端末は、自分で再起動する
    # Muse に登録した端末は、前の持ち主の設定として待ち受けをオフに戻す。登録が済んでからオンにする
    print("書き込みました。スマートフォンの Muse アプリで、設定 > デバイス から MuseGadget-… を追加してください。\n"
          "登録が済むと「Hey Muse」の待ち受けを始めるので、ケーブルはまだ抜かないでください(20分まで待ちます)", flush=True)
    say(port, "status", r'"link":\{"paired":true,"state":"Online"', seconds=20 * 60,
        silent="登録を確かめられませんでした。登録したあとで、端末の Settings > Sound > Wake word をオンにしてください")
    say(port, "wake.on", r'@wake \{"enabled":true')
    print("「Hey Muse」の待ち受けを始めました")


def restore(folder, port):
    mac = re.search(r"^MAC:\s*([0-9a-f:]{17})", esptool(port, "read-mac"), re.M | re.I)
    saved = folder / f"watcher-factory-{mac[1].replace(':', '').lower() if mac else ''}.bin"
    if not saved.exists():
        raise Failed(f"この端末の工場出荷時のデータがありません: {saved}")
    esptool(port, "write-flash", hex(FACTORY), saved)
    restart(port)
    print("工場出荷時のデータを書き戻しました")


def main(args):
    slow_down()
    if args[:1] == ["esptool"]:
        import esptool as tool

        sys.argv = args
        return tool._main()
    port = None
    if "--port" in args:
        at = args.index("--port")
        port = args[at + 1]
        del args[at:at + 2]
    if args[:1] == ["install"] and len(args) == 3:
        install(Path(args[1]), Path(args[2]), port or find_port())
    elif args[:1] == ["restore"] and len(args) == 2:
        restore(Path(args[1]), port or find_port())
    else:
        sys.exit(__doc__)


if __name__ == "__main__":
    try:
        main(sys.argv[1:])
    except Failed as problem:
        sys.exit(str(problem))
