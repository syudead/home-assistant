#!/usr/bin/env python3
"""iPad の画面の声を Muse につなぐ中継。画面とは WebSocket で、Muse とは Muse Gadget SDK で話す。

画面は「Hey Muse」に気づくまで何も送らない。気づいたら、その少し前からの音を送ってくる。中継は、登録した声かを
確かめてから Muse との通話を始め、1つの用件が済んだら切る。ここには認証がないので、home-assistant からだけ届く
ソケットで待つ。画面との取り決めは README.md にある。
"""
import asyncio
import collections
import contextlib
import json
import logging
import os
import signal
import sys
import time
from pathlib import Path

import numpy as np
from musegadget import config, identity, muse_api, server_hosts, tls
from musegadget.link_client import DeviceDescription, LinkSession
from musegadget.voice_call import (TRANSPORT_READY_TIMEOUT_S, AudioChunk, ResponseDone, ResponseStarted,
                                   TranscriptDelta, TranscriptDone, VoiceCall, Working)
from websockets.asyncio.server import serve, unix_serve
from websockets.exceptions import ConnectionClosed

sys.path.insert(1, str(Path(__file__).resolve().parent.parent))
from terminal import Link, NoCommands, read_sdk_token  # noqa: E402

from one_turn import BELOW_CLEAN_DB, BELOW_DB, OneTurn, asks  # noqa: E402
from voices import RATE, Voices, levels_db  # noqa: E402

log = logging.getLogger("relay")

SECOND = RATE * 2
FRAME = RATE // 25 * 2              # 40ms。SDK の1回分
SEED = SECOND * 3 // 10             # 検出は言い終わりから約 300ms 遅れるので、その分をさかのぼって送る
MATCH_BEFORE = SECOND * 13 // 10    # 声の判定に使う、検出より前の音
MATCH_STEP = SECOND // 2
MATCH_LONGEST = SECOND * 5 // 2     # 検出のあと、これだけ聞いても登録した声と言えなければ断る
MATCH_SURE = 0.05                   # 「Hey Muse」だけで通すときは、これだけ厳しくする
HELD = SECOND * 5 // 2             # 何か言われるまでは送らず、これだけためておく
LONGEST_WAITING = SECOND * 60       # つながるまでためておく音の上限
CALLER_DB, MOST_GAIN = -24.0, 30.0  # 呼んだ人の声がこの大きさになるように、音を大きくする。通話の間は変えない
MODES = ("raw", "clean")             # 画面のマイクの受け取り方(audio.js の MODES)
LONGEST_PAUSE = 30                  # pause の上限(分)
KEEP_SOUND = 3 * 24 * 3600          # 「聞こえ方を調べる」の音を残す長さ(秒)
AUDIBLE = 300                       # SDK と同じ、音があるとみなす大きさ
TAIL, TAIL_ASKED, STALL, UNFINISHED = 1.5, 0.3, 6.0, 15.0   # 返事の音の終わりの決め方。watcher/one_turn.h を参照


def louder(pcm, db):
    """音を db だけ大きくする。"""
    if db <= 0:
        return pcm
    x = np.frombuffer(pcm, "<i2").astype(np.float32) * 10 ** (db / 20)
    return np.clip(np.round(x), -32768, 32767).astype("<i2").tobytes()


def detected(m):
    """画面の検出器の数字。score は「Hey Muse」らしさ、rise は部屋の音より何 dB 大きかったか。"""
    return {k: round(float(m[k]), 2) for k in ("score", "rise", "room") if m.get(k) is not None}


def microphone(m):
    """画面のマイクの音の大きさ(dBFS)と、ブラウザの音の設定。"""
    mode = {"mode": m["mode"]} if m.get("mode") in MODES else {}
    label = {"label": m["label"][:80]} if isinstance(m.get("label"), str) else {}
    return mode | label | {k: round(m[k], 1) for k in ("room", "loudest", "gain", "echo", "noise", "auto", "rate") if isinstance(m.get(k), (int, float))}


class Microphone:
    """画面から届いた音を、SDK に渡す順にためる。"""

    def __init__(self):
        self._frames = collections.deque()
        self._part = self._held = b""
        self._more = asyncio.Event()

    @property
    def backlog_bytes(self):
        """たまっている分は、SDK が速めに送って追いつく。"""
        return len(self._frames) * FRAME

    def put(self, pcm, silent=False, hold=False):
        if hold:
            self._held = (self._held + pcm)[-HELD:]
            return
        held, self._held = self._held, b""
        data = self._part + (bytes(len(held) + len(pcm)) if silent else held + pcm)
        whole = len(data) // FRAME * FRAME
        self._frames.extend(data[i:i + FRAME] for i in range(0, whole, FRAME))
        self._part = data[whole:]
        while self.backlog_bytes > LONGEST_WAITING:
            self._frames.popleft()
        self._more.set()

    def drop_held(self, keep):
        """ためてある音を、終わりの keep バイトだけ残して捨てる。"""
        self._held = self._held[max(0, len(self._held) - keep // 2 * 2):]

    def __aiter__(self):
        return self

    async def __anext__(self):
        while not self._frames:
            self._more.clear()
            await self._more.wait()
        return self._frames.popleft()


class Speaker:
    """画面に返事の音を送り、画面がいま何を鳴らしているかを時計で見積もる。"""

    queue_bytes = SECOND            # 画面にためておく長さ。通信が揺れても途切れないようにする

    def __init__(self, send, latency):
        self._send = send
        self.output_latency = latency
        self._until = 0.0

    @property
    def queued_bytes(self):
        return max(0, int((self._until - time.monotonic()) * SECOND) // 2 * 2)

    def write(self, pcm):
        self._until = max(self._until, time.monotonic()) + len(pcm) / SECOND
        self._send(bytes(pcm))
        return self.queued_bytes

    def flush(self):
        left, self._until = self.queued_bytes, 0.0
        if left:
            self._send({"t": "flush"})
        return left

    def close(self):
        pass


class Call:
    """1回の呼びかけ。"""

    def __init__(self, relay, send, *, wake, before, latency, room=None, clean=False):
        self.relay, self.send, self.wake = relay, send, wake
        self._latency = latency
        self._below = BELOW_CLEAN_DB if clean else BELOW_DB
        self._room = room           # 呼ばれる前の部屋の音(dBFS)。画面が長く聞いて測ったもの
        self.gain = 0.0 if wake else relay.gain
        self.levels = None          # 呼んだ人の声と部屋の音(dBFS)
        self._before = before       # 検出より前の音が、あと何バイト届くか
        self._early = b""
        self._after = bytearray()   # 検出よりあとの音。声の判定が終わるまでだけためる
        self._matching = wake and relay.voices.checking
        self._got = asyncio.Event()
        self.mic = Microphone()
        self.speaker = Speaker(send, latency)
        self.turn = OneTurn(time.monotonic(), below=self._below) if before <= 0 else None
        self.voice = None
        self._shown = None
        self._working = self._responding = self._replying = False
        self._words = ""
        self._silence = float("inf")   # 最後に音があってから、無音がどれだけ届いたか(秒)
        self._came = self._sounded = 0.0
        self.score = None

    # ---- 画面から届く音 ----

    def hear(self, pcm):
        now = time.monotonic()
        if self._before > 0:
            part, pcm = pcm[:self._before], pcm[self._before:]
            self._early += part
            self._before -= len(part)
            if self._before > 0:
                return
            self._start(now)
        if not pcm:
            return
        pcm = louder(pcm, self.gain)
        if self._matching:
            self._after += pcm
            self._got.set()
        was_open = self.turn.open
        if was_open and not (self.voice and self.voice._gated()):
            db = levels_db(pcm)
            for i, value in enumerate(db):
                self.turn.sound(now - (len(db) - 1 - i) * 0.02, float(value))
        # マイクを閉じている間は無音を送る。Muse の側も、話が終わったと分かる
        self.mic.put(pcm, silent=not was_open, hold=self.turn.holds)
        self._forget_wake(now)

    def _start(self, now):
        db = levels_db(self._early[-SECOND:])
        smooth = np.convolve(db, np.ones(3) / 3, "valid") if len(db) >= 3 else db
        caller = float(smooth.max()) if len(smooth) else -100.0
        room = self._room
        if room is None:
            before = levels_db(self._early[:-SECOND])
            room = float(np.percentile(before, 80)) if len(before) else -100.0
        # 離れた声や、iPad のマイクのように小さい音のままでは、声とみなせず、Muse も聞き取りにくい。
        # 呼んだ人の声に合わせて全部を同じだけ大きくするので、テレビの音との差は変わらない
        if self.wake:
            self.levels = caller, room
            self.gain = self.relay.gain = min(MOST_GAIN, max(0.0, CALLER_DB - caller))
        self._early = louder(self._early, self.gain)
        self.turn = OneTurn(now, caller + self.gain, room + self.gain, self._below)
        seed = self._early[-SEED:]
        for i, value in enumerate(tail := levels_db(seed)):
            self.turn.sound(now - (len(tail) - i) * 0.02, float(value))
        self.mic.put(seed, hold=True)
        self._forget_wake(now)

    def _forget_wake(self, now):
        """「Hey Muse」のあとに切れ目があれば、そこまでの音は Muse に送らない。続けて話したときは、頭を切らないように残す。"""
        if self.turn.gap_at is not None:
            self.mic.drop_held(int((now - self.turn.gap_at) * SECOND))
            self.turn.gap_at = None

    # ---- 登録した声か ----

    async def _matches(self):
        """登録した声なら True。「Hey Muse」だけではっきりしなければ、続く用件も聞いて決める。"""
        voices, need = self.relay.voices, 0
        while True:
            while (self.turn is None or len(self._after) < need) and not (self.turn and not self.turn.open):
                self._got.clear()
                await self._got.wait()
            heard = self._early[-MATCH_BEFORE:] + bytes(self._after)
            caller, room = self.levels
            self.score = await asyncio.to_thread(voices.score, heard, caller - room)
            if self.score >= (MATCH_SURE if need == 0 else 0):
                return True
            # 話し終わったあとは、もう手がかりが増えない
            if len(self._after) >= MATCH_LONGEST or not self.turn.open:
                return False
            need = len(self._after) + MATCH_STEP

    # ---- Muse ----

    def _event(self, event):
        now = time.monotonic()
        if isinstance(event, ResponseStarted):
            self._responding, self._replying, self._words = True, False, ""
        elif isinstance(event, (TranscriptDelta, TranscriptDone)):
            if not self._words:
                self.turn.said = ""
            if not self._replying:      # 言葉だけが先に届いた。音はこれから来る
                self._replying, self._silence, self._came, self._sounded = True, 0.0, now, now
            self._words = event.text if isinstance(event, TranscriptDone) else self._words + event.text
            self.turn.said = self._words
            self.send({"t": "said", "text": self._words})
        elif isinstance(event, ResponseDone):
            self._responding = False
        elif isinstance(event, AudioChunk):
            x = np.frombuffer(event.pcm, "<i2").astype(np.float32)
            loud = float(np.sqrt((x ** 2).mean())) >= AUDIBLE
            self._silence = 0.0 if loud else self._silence + len(x) / RATE
            self._replying = self._replying or loud
            self._came = now
            self._sounded = now if loud else self._sounded
        elif isinstance(event, Working):
            self._working = event.working

    def _heard(self, event):
        """SDK は、聞き取った文を知らせてくれない。"""
        if event.get("type") == "conversation.item.input_audio_transcription.completed":
            text = event.get("transcript")
            if isinstance(text, str) and text.strip():
                self.send({"t": "heard", "text": text.strip()})
                self.turn.heard(time.monotonic(), text)

    def _answering(self, now):
        if not self._replying:
            return False
        if self.speaker.queued_bytes > 0 and self._silence < TAIL:
            self._sounded = now
            return True
        # 「返事は終わり」の知らせは、遅れている音を追い越して届くことがある
        tail = TAIL_ASKED if asks(self._words) else TAIL
        if self._responding:       # 数を数える間のように、まだ話し終えていない無音では切らない
            going = now - self._sounded < UNFINISHED
        else:
            going = self._silence < tail and now - self._came < STALL
        if not going:
            self._replying = False
        return going

    async def _watch(self):
        """用件が済んだら終わる。"""
        while True:
            await asyncio.sleep(0.02)
            if self.turn is None:
                continue
            now = time.monotonic()
            answering = self._answering(now)
            live = self.voice is not None and self.voice.ready.is_set()
            if self.turn.step(now, live=live, answering=answering, working=self._working):
                return self.turn.why
            if not self._matching:
                self._show("answering" if answering else "listening" if self.turn.open else "working")

    def _show(self, state):
        if state != self._shown:
            self._shown = state
            self.send({"t": "call", "state": state})

    async def _talk(self):
        async with self.relay.connect() as connected:     # 声を確かめている間に、つなぐ準備を進める
            if self._matching:
                if not await self._matches():
                    return "other voice"
                self._matching, self._after = False, bytearray()
            session, node_id = await connected
            self.voice = VoiceCall(session, device_id=node_id, on_event=self._event, idle_timeout=90, overall_timeout=180)
            gate = self.voice._reply_gate
            original = gate.event

            def event(data):
                self._heard(data)
                return original(data)
            gate.event = event
            # 止めるときは、SDK が必ず end-call を送る
            return await self.voice.run(self.mic, self.speaker, realtime_input=True)

    async def run(self):
        """終わった理由を返す。"""
        tasks = [asyncio.create_task(self._watch()), asyncio.create_task(self._talk())]
        try:
            done, _ = await asyncio.wait(tasks, return_when=asyncio.FIRST_COMPLETED)
            return next(iter(done)).result()
        finally:
            for task in tasks:
                task.cancel()
            await asyncio.gather(*tasks, return_exceptions=True)


class Relay:
    def __init__(self, link, voices):
        self.link, self.voices = link, voices
        self.calling = None
        self.paused = 0.0       # この時刻まで、通話を始めない(pause)
        self.mic = None         # 画面のマイクの音の大きさ(mic)
        self.gain = 0.0         # 直前の呼びかけに合わせた大きさ。ボタンで始めたときに使う
        self.folder = Path(os.environ.get("VOICE_DATA") or config.state_dir())
        # 声が届かない理由を調べるための数字。話した内容は残さない。中継が動き直しても残す
        self.recent = collections.deque(maxlen=100)
        with contextlib.suppress(OSError, ValueError):
            self.recent.extend(json.loads((self.folder / "recent.json").read_text(encoding="utf-8")))
        self.stop = lambda: None
        self.screens = set()

    def note(self, **numbers):
        self.recent.append({"at": int(time.time()), **numbers})
        with contextlib.suppress(OSError):
            (self.folder / "recent.json").write_text(json.dumps(list(self.recent)), encoding="utf-8")

    def sound(self, mode):
        """「聞こえ方を調べる」の間の音の置き場所。"""
        return self.folder / f"test-{mode}.pcm"

    def forget_sounds(self):
        for mode in MODES:
            with contextlib.suppress(FileNotFoundError):
                if time.time() - self.sound(mode).stat().st_mtime > KEEP_SOUND:
                    self.sound(mode).unlink()

    def muse(self):
        state, _ = config.pairing_state()
        if state != config.VALID:
            return "unpaired"
        return "ready" if self.link.vm_id else "waiting"

    def state(self):
        return {"t": "state", "muse": self.muse(), **self.voices.public()}

    def tell(self):
        for send in list(self.screens):
            send(self.state())

    def pair(self, m):
        """PC で済ませた Muse への登録を受け取る(register.py)。まずいことがあれば、それを返す。

        トークンは使うたびに新しくなるので、渡した側の PC では、もう使わない。
        """
        if config.pairing_state()[0] in (config.VALID, config.UNCLEAR):     # LAN のだれかに、別の Muse へ変えられないように
            return "もう Muse に登録しています。Muse アプリで端末を消してから、やり直してください"
        who, pairing, token = m.get("identity"), m.get("pairing"), m.get("sdk_token")
        if not isinstance(who, dict) or not isinstance(pairing, dict) or config.pairing_problem(pairing) \
                or not isinstance(token, str) or not config._SDK_TOKEN.fullmatch(token):
            return "登録の内容が正しくありません"
        folder = config.state_dir()
        config.save_json(config.IDENTITY_FILE, {"mac": who.get("mac")})
        with open(os.open(folder / config.SDK_TOKEN_FILE, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as f:
            f.write(token)
        config.save_pairing(pairing)
        return None

    async def watch_link(self):
        told = None
        while True:
            if told != (told := self.muse()):
                self.tell()
            self.forget_sounds()
            await asyncio.sleep(1)

    @contextlib.asynccontextmanager
    async def connect(self):
        """通話用の接続を裏で用意する。SDK の voice-call コマンドと同じやり方。"""
        stop, running = asyncio.Event(), []

        async def prepare():
            _, pairing = config.pairing_state()
            node_id = self.link.identity.paired_node_id(pairing) if pairing else None
            if not node_id or not pairing.get("access_token"):
                raise ConnectionError("Muse に登録していません")
            vms, status = await asyncio.wait_for(asyncio.to_thread(
                muse_api.fetch_vms_with_status, pairing["access_token"],
                muse_api.api_root(pairing.get("api_url_v2", ""))), muse_api.FETCH_TIMEOUT_S)
            vm = next((v for v in vms or [] if muse_api.vm_session_id(v) == self.link.vm_id), None)
            if status != 200 or vm is None:
                raise ConnectionError("Muse が見つかりません")
            owner = config.pairing_owner(pairing)
            session = LinkSession(
                noise_host=server_hosts.noise_host(pairing.get("noise_host")), vm_id=self.link.vm_id,
                vm_auth_token=vm["vm_auth_token"], app_id="hatch-web", register_device=False,
                device=DeviceDescription(node_id, "Muse voice", "1", {}),
                run_command=lambda *_: {"ok": False, "error": "unsupported command"},
                owner_guard=lambda: config.pairing_is(owner))
            running.append(asyncio.create_task(session.run(stop)))
            await session.wait_transport_ready(TRANSPORT_READY_TIMEOUT_S)
            return session, node_id

        ready = asyncio.create_task(prepare())
        try:
            yield ready
        finally:
            ready.cancel()
            await asyncio.gather(ready, return_exceptions=True)
            stop.set()
            for task in running:
                await asyncio.wait([task], timeout=3)
                task.cancel()
                await asyncio.gather(task, return_exceptions=True)

    # ---- 画面とのやり取り ----

    async def screen(self, ws):
        out = asyncio.Queue()
        send = out.put_nowait

        async def deliver():
            while True:
                message = await out.get()
                await ws.send(message if isinstance(message, bytes) else json.dumps(message, ensure_ascii=False))

        delivering = asyncio.create_task(deliver())
        self.screens.add(send)
        send(self.state())
        call = task = enrolling = testing = None

        async def talk(call):
            began, error, why = time.monotonic(), None, "error"
            try:
                why = await call.run()
            except asyncio.CancelledError:
                why = "hung up"
                raise
            except Exception as exc:
                # 中身には、認証情報や話した内容が入ることがある
                log.warning("通話に失敗しました (%s)", type(exc).__name__)
                error = "Muse につながりませんでした"
            finally:
                self.calling = None
                score = "" if call.score is None else f"、声の判定 {call.score:+.2f}"
                log.info("通話 %.1f 秒、%s%s", time.monotonic() - began, why, score)
                self.note(why=why, seconds=round(time.monotonic() - began, 1),
                          gain=round(call.gain, 1), levels=call.levels and [round(v, 1) for v in call.levels],
                          match=call.score and round(call.score, 2), spoke=bool(call.turn and call.turn.spoke), **call.detected)
                if not error and call.old_screen:       # 開いたままの画面は、自分が古いことに気づけない
                    error = "画面が古い版です。アプリを閉じて開き直してください"
                send({"t": "end", "why": why, **({"error": error} if error else {})})

        try:
            async for message in ws:
                if isinstance(message, bytes):
                    if len(message) % 2:
                        continue
                    if testing is not None:
                        if len(testing[1]) < SECOND * 40:
                            testing[1].extend(message)
                    elif enrolling is not None:
                        if len(enrolling[1]) < SECOND * 15:
                            enrolling[1].extend(message)
                    elif task and not task.done():
                        call.hear(message)
                    continue
                m = json.loads(message)
                kind = m.get("t")
                if kind == "call" and time.monotonic() < self.paused:
                    self.note(why="paused", **detected(m))
                    send({"t": "end", "why": "paused"})
                elif kind == "call":
                    if self.calling or self.muse() != "ready":
                        send({"t": "end", "why": "busy", "error": "ほかの画面で通話中です" if self.calling else
                              "Muse に登録していません" if self.muse() == "unpaired" else "Muse につながっていません"})
                        continue
                    room = m.get("room")
                    call = Call(self, send, clean=m.get("mode") == "clean", room=None if room is None else min(0.0, max(-100.0, float(room))), wake=bool(m.get("wake")), before=int(m.get("before", 0)),
                                latency=min(1.0, max(0.05, float(m.get("latency", 0.2)))))
                    call.detected, call.old_screen = detected(m), "mode" not in m
                    self.calling = call
                    task = asyncio.create_task(talk(call))
                    await asyncio.sleep(0)      # 始まる前に切られると、後始末をしないまま通話中になってしまう
                elif kind == "pause":       # 合成音声を流す試験の間、画面が反応しても Muse へ送らない。忘れても必ず戻る
                    self.paused = time.monotonic() + 60 * min(LONGEST_PAUSE, max(0, float(m["minutes"])))
                    send({"t": "paused", "minutes": round((self.paused - time.monotonic()) / 60, 1)})
                elif kind == "missed":
                    self.note(why="missed", **detected(m))
                elif kind == "mic":
                    self.mic = {"at": int(time.time()), **microphone(m)}
                elif kind == "test" and m.get("mode") in MODES:
                    testing = (m["mode"], bytearray())
                elif kind == "tested":
                    if testing is not None and m.get("mode") == testing[0]:
                        (mode, pcm), testing = testing, None
                        with open(os.open(self.sound(mode), os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "wb") as f:
                            f.write(pcm)
                        self.note(why="test", heard=int(m["heard"]), scores=[round(float(v), 2) for v in m["scores"]][:20],
                                  **microphone(m))
                    else:           # 途中でやめた
                        testing = None
                elif kind == "test-sound" and m.get("mode") in MODES:
                    path = self.sound(m["mode"])
                    data = path.read_bytes() if path.exists() else b""
                    send({"t": "test-sound", "mode": m["mode"], "bytes": len(data)})
                    for i in range(0, len(data), SECOND):
                        send(data[i:i + SECOND])
                elif kind == "recent":
                    send({"t": "recent", "mic": self.mic, "recent": list(self.recent)})
                elif kind == "hangup":
                    if task:
                        task.cancel()
                elif kind == "enroll":
                    enrolling = (int(m["index"]), bytearray())
                elif kind == "enrolled" and enrolling is not None:
                    (index, pcm), enrolling = enrolling, None
                    problem = (await asyncio.to_thread(self.voices.learn, index, bytes(pcm))
                               if self.voices.available else "声の判定を使えません")
                    send({"t": "enrolled", "index": index, "problem": problem})
                elif kind == "enroll-cancel":
                    enrolling = None
                elif kind == "enroll-save":
                    self.voices.finish(str(m.get("name") or "自分")[:30])
                    self.tell()
                elif kind == "remove":
                    self.voices.remove(m.get("id"))
                    self.tell()
                elif kind == "pair":
                    problem = self.pair(m)
                    send({"t": "paired", "problem": problem})
                    if not problem:                 # 登録を読み直すため、いったん終わる。home-assistant が動かし直す
                        log.info("Muse への登録を受け取りました")
                        await asyncio.sleep(0.5)
                        self.stop()
                elif kind == "settings":
                    self.voices.set(m["only"], m["level"])
                    self.tell()
        except (ConnectionClosed, ValueError, KeyError, TypeError) as exc:
            if not isinstance(exc, ConnectionClosed):
                log.warning("画面から読めないものが届きました (%s)", type(exc).__name__)
        finally:
            self.screens.discard(send)
            if task:
                task.cancel()
                await asyncio.gather(task, return_exceptions=True)
            delivering.cancel()
            await asyncio.gather(delivering, return_exceptions=True)


async def run():
    here = Path(__file__).resolve().parent
    link = Link(identity=identity.load_or_create(), executor=NoCommands(), sdk_token=read_sdk_token(),
                display_name=os.environ.get("VOICE_NAME") or "家の画面", model_id="home-panel",
                model_name="Home panel", guide=None)
    voices = await asyncio.to_thread(Voices, os.environ.get("VOICE_DATA") or config.state_dir(), os.environ.get("VOICE_MODEL") or here / "speaker.onnx")
    if not voices.available:
        log.warning("声の判定を使えません (%s)", voices._problem)
    relay = Relay(link, voices)
    relay.stop = link.stop
    loop = asyncio.get_running_loop()
    for signum in (signal.SIGTERM, signal.SIGINT):
        loop.add_signal_handler(signum, link.stop)
    options = {"max_size": 1 << 20, "compression": None}
    socket = os.environ.get("VOICE_SOCKET")
    async with (unix_serve(relay.screen, socket, **options) if socket else
                serve(relay.screen, "127.0.0.1", int(os.environ.get("VOICE_PORT", "8765")), **options)):
        service = asyncio.create_task(link.run())
        helpers = [asyncio.create_task(relay.watch_link()), asyncio.create_task(link.keep_token_fresh())]
        # どれかが予期せず終わったら、プログラムごと終わらせて再起動に任せる
        await asyncio.wait([service, *helpers], return_when=asyncio.FIRST_COMPLETED)
        link.stop()
        for task in helpers:
            task.cancel()
        for result in await asyncio.gather(service, *helpers, return_exceptions=True):
            if isinstance(result, Exception):
                raise result


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(message)s", stream=sys.stderr)
    logging.getLogger("websockets").setLevel(logging.WARNING)   # 認証ヘッダーをログに出さない
    tls.client_context()
    asyncio.run(run())
