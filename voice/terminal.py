"""「Hey Muse」で Muse と話す音声端末。Muse Gadget SDK の Linux 版を使う。

  terminal.py run   待ち受けと通話。登録や音声機器がまだなら、できるまで待つ。
  terminal.py pair  Windows で Muse アプリに登録する。Bluetooth は、標準入出力の先の pc.ps1 が受け持つ。
                    Raspberry Pi では、SDK の musegadget pair を使う。
"""
import asyncio
import ctypes
import io
import logging
import math
import os
import shlex
import signal
import struct
import subprocess
import sys
import threading
import time
import types
import wave
from pathlib import Path

from musegadget import config, identity, tls
from musegadget.pair import PairOutcome, pair
from musegadget.service import Service

log = logging.getLogger("voice-terminal")

CARD = os.environ.get("VOICE_CARD") or "Array"
TOKEN_CHECK_S = 600
RETRY_MIN_S = 5
RETRY_MAX_S = 60
CHILD = [sys.executable, "-m", "musegadget"]
MISSING = f"音声機器 {CARD} が見つかりません。USB の接続を確かめてください"


class NoCommands:
    """Muse に何も実行させない。SDK の標準では、Muse がこの機械でコマンドを実行できる。"""

    def specs(self, **_):
        return {}

    def run(self, name, params, timeout_ms=None):
        return {"ok": False, "error": "unsupported command"}


class Link(Service):
    """Muse との接続を保ち、どの Muse につながったかを覚える。トークンの更新と Muse を起こすのは SDK がする。"""

    vm_id = None

    async def serve(self, session, vm, stop):
        from musegadget import muse_api

        self.vm_id = muse_api.vm_session_id(vm)
        return await super().serve(session, vm, stop)

    async def keep_token_fresh(self):
        # SDK は接続し直すときにだけトークンの期限を見る。接続が続くと通話用のトークンが切れるので、ここでも見る。
        while True:
            await asyncio.sleep(TOKEN_CHECK_S)
            state, pairing = config.pairing_state()
            if state == config.VALID and config.pairing_problem(pairing) is None:
                await self._maybe_refresh(pairing)


def card_present():
    try:
        listed = subprocess.run(["arecord", "-l"], capture_output=True, text=True, timeout=10).stdout
    except (OSError, subprocess.TimeoutExpired):
        return False
    return f": {CARD} [" in listed


def find_respeaker():
    for device in Path("/sys/bus/usb/devices").glob("*"):
        try:
            if ((device / "idVendor").read_text(), (device / "idProduct").read_text()) == ("2886\n", "001a\n"):
                return "/dev/bus/usb/{:03d}/{:03d}".format(
                    int((device / "busnum").read_text()), int((device / "devnum").read_text()))
        except OSError:
            continue
    return None


def reset_microphone():
    """reSpeaker XVF3800 を再起動し、つながり直すまで待つ。

    電源が入ったまま Raspberry Pi だけが再起動すると、音を取れなくなることがある。命令は Seeed の xvf_host.py の
    REBOOT と同じ。https://forum.seeedstudio.com/t/respeaker-xvf3800-hangs-after-computer-reboot/294782
    """
    import fcntl

    path = find_respeaker()
    if path is None:
        return
    log.info("reSpeaker を再起動します")
    value = ctypes.create_string_buffer(b"\x01", 1)
    # struct usbdevfs_ctrltransfer: 機器あてのベンダー要求、命令 7、宛先 48、1 バイト、1 秒
    request = struct.pack("@BBHHHIP", 0x40, 0, 7, 48, 1, 1000, ctypes.addressof(value))
    try:
        with open(path, "r+b", buffering=0) as device:
            fcntl.ioctl(device, 0xC0185500, request)   # USBDEVFS_CONTROL
    except OSError as exc:
        # 応答の前に切れることがあるので、失敗とは限らない
        log.info("reSpeaker の応答: %s", exc)
    deadline = time.monotonic() + 15
    while time.monotonic() < deadline and find_respeaker() == path:
        time.sleep(0.1)
    while time.monotonic() < deadline and not card_present():
        time.sleep(0.5)


def play(wav):
    try:
        subprocess.run(["aplay", "-q"], input=wav, timeout=10, stderr=subprocess.DEVNULL)
    except (OSError, subprocess.TimeoutExpired):
        pass


def error_tone():
    """通話につながらなかったことを知らせる、低い2音。"""
    rate = 24000
    samples = [int(6000 * math.sin(2 * math.pi * (330 if i < rate // 5 else 220) * i / rate))
               for i in range(rate * 2 // 5)]
    out = io.BytesIO()
    with wave.open(out, "wb") as w:
        w.setparams((1, 2, rate, 0, "NONE", ""))
        w.writeframes(struct.pack(f"<{len(samples)}h", *samples))
    play(out.getvalue())


async def listen(link, vm_id):
    """待ち受けと通話を、終わるまで続ける。戻り値は (1度でも待ち受けたか, 通話の途中で終わったか)。"""
    child = await asyncio.create_subprocess_exec(
        *CHILD, "voice-call", "--vm-id", vm_id, "--live", "--wake-word",
        *shlex.split(os.environ.get("VOICE_ARGS", "")), stdout=asyncio.subprocess.PIPE)

    async def follow_vm():
        while link.vm_id == vm_id:
            await asyncio.sleep(1)
        log.info("つなぐ Muse が変わったので、待ち受けをやり直します")
        child.terminate()

    follower = asyncio.create_task(follow_vm())
    listened = calling = False
    try:
        async for raw in child.stdout:
            line = raw.decode(errors="replace").rstrip()
            log.info("%s", line)
            if line.startswith("Listening locally"):
                listened, calling = True, False
            elif line.startswith("Hey Muse detected"):
                calling = True
        await child.wait()
    finally:
        follower.cancel()
        if child.returncode is None:
            child.terminate()
            try:
                await asyncio.wait_for(child.wait(), 10)
            except asyncio.TimeoutError:
                child.kill()
                await child.wait()
    return listened, calling


async def terminal(link):
    told = None
    delay = RETRY_MIN_S
    await asyncio.to_thread(reset_microphone)
    while True:
        if link.vm_id is None:
            waiting = "Muse につながるのを待っています(未登録なら先に登録してください)"
        elif not await asyncio.to_thread(card_present):
            waiting = MISSING
        else:
            waiting = None
        if waiting:
            if waiting != told:
                log.info("%s", waiting)
            told = waiting
            await asyncio.sleep(2)
            continue
        told = None
        listened, calling = await listen(link, link.vm_id)
        if calling:
            await asyncio.to_thread(error_tone)
        delay = RETRY_MIN_S if listened else min(delay * 2, RETRY_MAX_S)
        log.info("待ち受けが止まりました。%d 秒後にやり直します", delay)
        await asyncio.sleep(delay)
        if not listened:
            await asyncio.to_thread(reset_microphone)


def read_sdk_token():
    try:
        return config.sdk_token()
    except ValueError as exc:
        log.warning("SDK トークンが正しくありません: %s", exc)
        return None


async def run():
    link = Link(identity=identity.load_or_create(), executor=NoCommands(), sdk_token=read_sdk_token(),
                display_name=os.environ.get("VOICE_NAME") or "音声端末", model_id="respeaker-xvf3800",
                model_name="reSpeaker XVF3800", guide=None)
    loop = asyncio.get_running_loop()
    for signum in (signal.SIGTERM, signal.SIGINT):
        loop.add_signal_handler(signum, link.stop)
    service = asyncio.create_task(link.run())
    helpers = [asyncio.create_task(terminal(link)), asyncio.create_task(link.keep_token_fresh())]
    # どれかが予期せず終わったら、プログラムごと終わらせて再起動に任せる
    await asyncio.wait([service, *helpers], return_when=asyncio.FIRST_COMPLETED)
    link.stop()
    for task in helpers:
        task.cancel()
    results = await asyncio.gather(service, *helpers, return_exceptions=True)
    for result in results:
        if isinstance(result, Exception):
            raise result


class BridgeServer:
    """SDK の BleServer の代わり。Bluetooth でやり取りする中身を、行ごとの16進で PC と受け渡しする。

    PC へ: name <名前> / tx <16進> / disconnect。PC から: rx <16進> / mtu <数> / gone。
    中身は SDK が端末とアプリの間で暗号化しているので、PC には読めない。
    """

    lines = None      # PC からの行
    out = None        # PC への行

    def __init__(self, local_name, on_write, on_disconnect):
        self._name, self._on_write, self._on_disconnect = local_name, on_write, on_disconnect
        self._mtu = 23
        self._lock = threading.Lock()
        self._stopped = threading.Event()

    def _say(self, text):
        with self._lock:
            print(text, file=self.out, flush=True)

    def mtu(self):
        return self._mtu

    def send_packets(self, packets):
        for packet in packets:
            self._say("tx " + packet.hex())

    def disconnect(self, delay):
        timer = threading.Timer(delay, self._say, ["disconnect"])
        timer.daemon = True
        timer.start()

    def open(self):
        pass

    def _read(self):
        try:
            for line in self.lines:
                kind, _, value = line.strip().partition(" ")
                if kind == "rx":
                    self._on_write(bytes.fromhex(value))
                elif kind == "mtu":
                    self._mtu = int(value)
                elif kind == "gone":
                    self._mtu = 23
                    self._on_disconnect()
        except (OSError, ValueError):
            log.exception("PC とのやり取りに失敗しました")
        self.stop()

    def run(self):
        self._say("name " + self._name)
        threading.Thread(target=self._read, daemon=True).start()
        self._stopped.wait()

    def stop(self):
        self._stopped.set()


def pair_through_pc():
    out, sys.stdout = sys.stdout, sys.stderr
    token = sys.stdin.readline().strip().lstrip("\ufeff")
    if token:
        os.environ[config.SDK_TOKEN_ENV] = token
    BridgeServer.lines, BridgeServer.out = sys.stdin, out
    sys.modules["musegadget.ble_server"] = types.SimpleNamespace(BleServer=BridgeServer)
    result = pair(on_open=lambda window: None, force="--force" in sys.argv)
    if result.outcome is PairOutcome.PAIRED and token:
        # 以後のトークンの更新でも使う
        path = config.state_dir() / config.SDK_TOKEN_FILE
        fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
        with open(fd, "w") as f:
            f.write(token)
    print("result " + result.outcome.value, file=out, flush=True)
    return 0 if result.outcome in (PairOutcome.PAIRED, PairOutcome.ALREADY_PAIRED) else 1


def main():
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(message)s", stream=sys.stderr)
    logging.getLogger("websockets").setLevel(logging.WARNING)   # 認証ヘッダーをログに出さない
    command = sys.argv[1] if len(sys.argv) > 1 else "run"
    if command == "pair":
        code = pair_through_pc()
        sys.stderr.flush()
        os._exit(code)   # 標準入力を待つスレッドを残さない
    if command != "run":
        sys.exit(__doc__)
    tls.client_context()
    asyncio.run(run())


if __name__ == "__main__":
    main()
