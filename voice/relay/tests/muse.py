"""模擬の Muse。voice/tests/sitecustomize.py の接続の部分を使い、通話の中身を日本語のやり取りに差し替える。

話の終わりは、本物と同じように Muse の側で決める。静かにならない限り、いつまでも聞き続ける。
"""
import asyncio
import base64
import importlib.util
import json
import math
import struct
import sys
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path[:0] = [str(HERE.parent), str(HERE.parents[1]), str(HERE.parents[1] / "tests")]
RATE = 24000
FRAME = RATE // 25


def tone(seconds, hz=600):
    return [struct.pack(f"<{FRAME}h", *(int(7000 * math.sin(2 * math.pi * hz * i / RATE))
                                        for i in range(n * FRAME, (n + 1) * FRAME))) for n in range(int(seconds * 25))]


class Muse:
    """calls に、通話ごとの {heard: 届いた音, asked: 聞き取った回数, ended: end-call が来たか} が残る。"""

    replies = ("暖房を23度にしました",)

    def __init__(self, replies=None, delay=0.0, overtaken=False, pause=0.0):
        self.replies = replies or self.replies
        self.delay, self.overtaken = delay, overtaken    # overtaken: 「返事は終わり」が、遅れた音を追い越す
        self.pause = pause       # 返事の途中の無音の秒数
        self.calls = []

    def install(self):
        spec = importlib.util.spec_from_file_location("fake_muse", HERE.parents[1] / "tests" / "sitecustomize.py")
        fake = importlib.util.module_from_spec(spec)     # 同じ名前のものが Python の側にもあるので、場所で読む
        spec.loader.exec_module(fake)
        fake.voice_call = self.call
        fake.note = lambda text: None
        fake.install()

    async def call(self, vm, media):
        from test_streaming import chunk, response

        record = {"heard": bytearray(), "asked": 0, "ended": False, "at": time.monotonic()}
        self.calls.append(record)
        start = json.loads((await vm.next_frame()).value.data)
        await vm.next_frame()
        await asyncio.sleep(self.delay)
        lock = asyncio.Lock()

        async def say(event, end=False):
            async with lock:
                await chunk(vm, media.stream_id, json.dumps(event).encode() + b"\n" if event else b"", end=end)

        await response(vm, media.stream_id, json.dumps({
            "type": "hatch.voice.session", "call_id": start["call_id"], "session_id": "fake"}).encode() + b"\n")

        def audio(pcm, n):
            return {"type": "continuous_audio_video.delta", "response_id": f"r{n}", "audio_delta": {
                "audio_frames": base64.b64encode(pcm).decode(), "format": {"type": "audio/pcm", "rate": RATE},
                "num_channels": 1, "num_frames": FRAME}}

        async def answer(n):
            text = self.replies[min(n, len(self.replies) - 1)]
            item, turn, rid = f"i{n}", f"t{n}", f"r{n}"
            await say({"type": "conversation.item.input_audio_transcription.completed", "item_id": item, "transcript": "暖房を23度にして"})
            await say({"type": "hatch.voice.turn_started", "submission_message_id": turn, "item_id": item})
            await say({"type": "response.created", "response": {"id": rid, "submission_message_id": turn}})
            await say({"type": "response.output_audio_transcript.delta", "response_id": rid, "delta": text})
            sound = tone(0.8) + [bytes(FRAME * 2)] * int(self.pause * 25) + tone(0.8)
            for i, pcm in enumerate(sound):
                if self.overtaken and i == 10:
                    await say({"type": "response.done", "response": {"id": rid, "status": "completed"}})
                await say(audio(pcm, n))
                await asyncio.sleep(0.03)
            if not self.overtaken:
                await say({"type": "response.done", "response": {"id": rid, "status": "completed"}})
            await say({"type": "hatch.voice.turn_settled", "response_message_id": turn, "async_handoffs_pending": 0})
            while True:                      # 本物は、話していない間も無音を送り続ける
                await say(audio(bytes(FRAME * 2), n))
                await asyncio.sleep(0.04)

        loud = quiet = 0
        answering = None
        try:
            while True:
                frame = await vm.next_frame()
                if frame.kind == "request" and frame.value.path == "/voice/end-call":
                    if answering:
                        answering.cancel()
                    await response(vm, frame.stream_id, b'{"ok":true,"result":{"ok":true}}', end=True)
                    record["ended"] = True
                    await say(None, end=True)
                    return
                event = json.loads(frame.value.data) if getattr(frame.value, "data", None) else {}
                if event.get("type") != "input_audio_buffer.append":
                    continue
                pcm = base64.b64decode(event["audio"])
                record["heard"] += pcm
                x = struct.unpack(f"<{len(pcm) // 2}h", pcm)
                if math.sqrt(sum(v * v for v in x) / len(x)) > 200:
                    loud, quiet = loud + 1, 0
                else:
                    quiet += 1
                if loud >= 5 and quiet >= 20:    # 0.8 秒静かになったら、話の終わり
                    loud = 0
                    if answering:
                        answering.cancel()
                    answering = asyncio.create_task(answer(record["asked"]))
                    record["asked"] += 1
        finally:
            if answering:
                answering.cancel()
