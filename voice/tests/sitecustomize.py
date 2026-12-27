"""テスト用: 端末の接続先を、本物の Muse の代わりに、同じプロセスの中の模擬の Muse にする。

PYTHONPATH に置くと Python の起動時に読まれる。通信の暗号と形式は SDK の実装をそのまま通る。
通話では、届いた声を FAKE_MUSE_DIR に保存し、声が途切れたら2秒の音を返して切る。
"""
import asyncio
import base64
import importlib.util
import json
import math
import os
import struct
import sys
import time
import traceback
from pathlib import Path
from unittest.mock import MagicMock

RATE = 24000
REPLY_HZ = 700
OUT = Path(os.environ.get("FAKE_MUSE_DIR", "/tmp"))


def note(text):
    with open(OUT / "muse.log", "a", encoding="utf-8") as f:
        f.write(text + "\n")


def line(event):
    return json.dumps(event).encode() + b"\n"


def rms(pcm):
    samples = struct.unpack(f"<{len(pcm) // 2}h", pcm)
    return math.sqrt(sum(s * s for s in samples) / max(1, len(samples)))


async def voice_call(vm, media):
    from test_streaming import chunk, response

    start = json.loads((await vm.next_frame()).value.data)
    assert start["type"] == "hatch.voice.call.start"
    await vm.next_frame()                                   # capability.offer
    await response(vm, media.stream_id, line({
        "type": "hatch.voice.session", "call_id": start["call_id"], "session_id": "fake"}))
    note("call")
    heard, loud_at, reply_at = bytearray(), None, None
    while reply_at is None:
        event = json.loads((await vm.next_frame()).value.data)
        if event["type"] != "input_audio_buffer.append":
            continue
        pcm = base64.b64decode(event["audio"])
        heard += pcm
        if rms(pcm) > 500:
            loud_at = time.monotonic()
        # 呼びかけのあとに用件が続くので、1.5 秒の沈黙で話し終わりとみなす
        elif loud_at and time.monotonic() - loud_at > 1.5 and len(heard) > 4 * RATE * 2:
            reply_at = time.monotonic()
    (OUT / "question.raw").write_bytes(heard)
    frame = RATE // 25
    for n in range(50):
        pcm = struct.pack(f"<{frame}h", *(
            int(8000 * math.sin(2 * math.pi * REPLY_HZ * i / RATE)) for i in range(n * frame, (n + 1) * frame)))
        await chunk(vm, media.stream_id, line({"type": "continuous_audio_video.delta", "audio_delta": {
            "audio_frames": base64.b64encode(pcm).decode(),
            "format": {"type": "audio/pcm", "rate": RATE}, "num_channels": 1, "num_frames": frame}}))
    await chunk(vm, media.stream_id, b"", end=True)
    while True:
        frame_ = await vm.next_frame()
        if frame_.kind == "request" and frame_.value.path == "/voice/end-call":
            await response(vm, frame_.stream_id, b'{"ok":true,"result":{"ok":true}}', end=True)
            note("end-call")
            return


async def serve(ws):
    from musegadget.noise import ApplicationResponse, ServiceFrame
    from test_link_client import FakeVm

    vm = FakeVm(ws)
    await vm.handshake()
    first = await vm.next_frame()
    if first.value.path.startswith("/voice/realtime"):
        await voice_call(vm, first)
        return
    vm.stream_id = first.stream_id
    await vm.send_frame(ServiceFrame.response(first.stream_id, ApplicationResponse(status=200, end_body=False)))
    message = await vm.next_message()
    note("register " + json.dumps(message["params"], ensure_ascii=False))
    await vm.send_message({"id": message["id"], "ok": True})
    try:
        while True:
            await vm.next_frame()
    except ConnectionError:
        pass            # 端末が止まった


def install():
    from musegadget import muse_api
    from musegadget.link_client import LinkSession
    from test_link_client import Pipe

    vm_id = "fake-vm"
    tasks = set()

    async def open_fake(self):
        to_device, to_vm = asyncio.Queue(), asyncio.Queue()
        task = asyncio.ensure_future(serve(Pipe(to_vm, to_device)))
        tasks.add(task)
        return Pipe(to_device, to_vm)

    muse_api.fetch_vms_with_status = lambda *_: (
        [{"vm_id": vm_id, "vm_name": "fake", "vm_auth_token": "fake", "is_default": True}], 200)
    LinkSession._open = open_fake


if os.environ.get("FAKE_MUSE_DIR"):
    try:
        if os.name == "nt":
            import windows  # noqa: F401  SDK を読み込めるようにする
        if importlib.util.find_spec("pytest") is None:
            sys.modules["pytest"] = MagicMock()     # 端末のイメージには入っていない。SDK のテスト部品が読み込むだけ
        install()
    except BaseException:
        # Python はここでの失敗を無視して続けるので、本物の Muse につながないように止める
        traceback.print_exc()
        os._exit(99)
