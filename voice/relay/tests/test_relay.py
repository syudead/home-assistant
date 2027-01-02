"""中継を、模擬の Muse と録音した声で試す。家電も、部屋の音も使わない。

SDK_TESTS に SDK の linux/tests を、SPEAKER_MODEL に声のモデルを指定して pytest で動かす。
"""
import asyncio
import json
import os
import sys
import time
import types
import wave
from pathlib import Path

import numpy as np
import pytest

HERE = Path(__file__).resolve().parent
sys.path[:0] = [str(HERE), str(HERE.parent), str(HERE.parents[1]), os.environ["SDK_TESTS"]]
from muse import RATE, Muse  # noqa: E402

import relay as relay_module  # noqa: E402
from musegadget import config, identity  # noqa: E402
from one_turn import OneTurn, asks, nothing, promises  # noqa: E402
from voices import PHRASES, Voices, trim  # noqa: E402
from websockets.asyncio.client import connect  # noqa: E402
from websockets.asyncio.server import serve  # noqa: E402

MODEL = os.environ.get("SPEAKER_MODEL", "")
CHUNK = RATE // 25 * 2


def recording(name):
    """voice/tests/calls の録音を 24 kHz にする。"""
    with wave.open(str(HERE.parents[1] / "tests" / "calls" / name)) as w:
        x = np.frombuffer(w.readframes(w.getnframes()), "<i2").reshape(-1, w.getnchannels())[:, 0].astype(float)
        rate = w.getframerate()
    at = np.arange(int(len(x) * RATE / rate)) * rate / RATE
    return np.interp(at, np.arange(len(x)), x).astype("<i2").tobytes()


def noise(seconds, level, seed=0):
    rng = np.random.default_rng(seed)
    return (rng.normal(size=int(RATE * seconds)) * level).astype("<i2").tobytes()


def voiced(seconds, level=4000, hz=150):
    """声のように、短い切れ目と倍音がある音。"""
    t = np.arange(int(RATE * seconds)) / RATE
    x = sum(np.sin(2 * np.pi * hz * k * t) / k for k in range(1, 12)) * (0.6 + 0.4 * np.sin(2 * np.pi * 4 * t))
    return (x * level).astype("<i2").tobytes()


@pytest.fixture
def state(tmp_path, monkeypatch):
    monkeypatch.setenv(config.STATE_DIR_ENV, str(tmp_path))
    config.save_pairing({"access_token": "a", "refresh_token": "r", "token_type": "device",
                         "node_id": "gadget-abcdef", "access_token_saved_at": int(time.time())})
    return tmp_path


class Screen:
    """iPad の画面の代わり。"""

    def __init__(self, ws):
        self.ws, self.messages, self.audio = ws, [], bytearray()
        self.reading = asyncio.create_task(self.read())

    async def read(self):
        async for m in self.ws:
            if isinstance(m, bytes):
                self.audio += m
            else:
                self.messages.append(json.loads(m))

    async def send(self, **m):
        await self.ws.send(json.dumps(m))

    async def speak(self, pcm, until=None):
        """実際の時間で、マイクの音を送る。"""
        began = time.monotonic()
        for i in range(0, len(pcm), CHUNK):
            if until and self.last("end"):
                return
            await self.ws.send(pcm[i:i + CHUNK])
            await asyncio.sleep(max(0, began + (i + CHUNK) / RATE / 2 - time.monotonic()))

    async def call(self, before, pcm, wake=True):
        await self.send(t="call", mode="raw", wake=wake, before=len(before), latency=0.1)
        if before:
            await self.ws.send(before)
        await self.speak(pcm, until="end")

    def last(self, kind):
        return next((m for m in reversed(self.messages) if m["t"] == kind), None)

    async def until(self, kind, seconds=5):
        for _ in range(int(seconds * 50)):
            if m := self.last(kind):
                return m
            await asyncio.sleep(0.02)
        pytest.fail(f"{kind} が来ない: {self.messages}")


def scenario(state, muse, body, voices=None):
    async def main():
        muse.install()
        link = types.SimpleNamespace(vm_id="fake-vm", identity=identity.load_or_create())
        relay = relay_module.Relay(link, voices or Voices(state, "ない"))
        async with serve(relay.screen, "127.0.0.1", 0, max_size=1 << 20) as server:
            port = server.sockets[0].getsockname()[1]
            async with connect(f"ws://127.0.0.1:{port}/", max_size=None) as ws:
                await body(Screen(ws), relay)
    asyncio.run(main())


HEY = noise(0.8, 20) + voiced(0.8)


def test_one_request(state):
    """用件を話し、返事を聞き、すぐに通話が終わる。"""
    muse = Muse(delay=1.5)

    async def body(screen, relay):
        await screen.call(HEY, voiced(1.5, hz=170) + noise(12, 20))
        end = await screen.until("end")
        assert end["why"] == "answered", screen.messages
        assert screen.last("heard")["text"] == "暖房を23度にして"
        assert screen.last("said")["text"] == "暖房を23度にしました"
        states = [m["state"] for m in screen.messages if m["t"] == "call"]
        assert states[0] == "listening" and "answering" in states and states.count("listening") == 1
        assert np.abs(np.frombuffer(bytes(screen.audio), "<i2")).max() > 5000
        assert relay.calling is None
    scenario(state, muse, body)
    call, = muse.calls
    assert call["ended"] and call["asked"] == 1
    # つながるまでの1.5秒に話した分も、頭から届く
    heard = np.abs(np.frombuffer(bytes(call["heard"]), "<i2").astype(float))
    assert heard[:RATE // 5].max() > 3000
    assert (heard > 500).sum() > RATE * 0.9


@pytest.mark.parametrize("level", [600, 1200])
def test_television_does_not_keep_the_call_open(state, level):
    """用件のあともテレビの声が続いていても、マイクを閉じて1回で終わる。"""
    muse = Muse()

    async def body(screen, relay):
        tv = voiced(20, level=level, hz=210)
        await screen.call(HEY, voiced(1.5, hz=170) + tv)
        assert (await screen.until("end"))["why"] == "answered"
    scenario(state, muse, body)
    assert muse.calls[0]["asked"] == 1 and len(muse.calls[0]["heard"]) < 12 * RATE * 2


def test_television_as_loud_as_the_caller_is_cut_off(state):
    muse = Muse()

    async def body(screen, relay):
        began = time.monotonic()
        await screen.call(HEY, voiced(1.5, hz=170) + voiced(25, level=4000, hz=210))
        assert (await screen.until("end"))["why"] == "answered"
        assert time.monotonic() - began < 18
    scenario(state, muse, body)
    assert muse.calls[0]["asked"] == 1


def test_a_question_reopens_the_microphone(state):
    muse = Muse(replies=("何度にしますか?", "23度にしました"))

    async def body(screen, relay):
        async def person():
            await screen.speak(voiced(1.2) + noise(3.6, 20) + voiced(1.0) + noise(14, 20), until="end")
        await screen.call(HEY, b"")
        await person()
        assert (await screen.until("end"))["why"] == "answered"
    scenario(state, muse, body)
    assert muse.calls[0]["asked"] == 2


def test_reply_that_arrives_after_done_is_played_to_the_end(state):
    muse = Muse(overtaken=True)

    async def body(screen, relay):
        await screen.call(HEY, voiced(1.2) + noise(12, 20))
        assert (await screen.until("end"))["why"] == "answered"
        loud = np.abs(np.frombuffer(bytes(screen.audio), "<i2")) > 1000
        assert loud.sum() / RATE > 1.3
    scenario(state, muse, body)


def test_a_pause_in_the_reply_does_not_end_the_call(state):
    """数を数える間のように、返事の途中で黙っても、最後まで鳴らす。"""
    muse = Muse(pause=3.0)

    async def body(screen, relay):
        await screen.call(HEY, voiced(1.2) + noise(14, 20))
        assert (await screen.until("end"))["why"] == "answered"
        loud = np.abs(np.frombuffer(bytes(screen.audio), "<i2")) > 1000
        assert loud.sum() / RATE > 1.3
    scenario(state, muse, body)


def test_nobody_spoke_and_hang_up_and_busy(state):
    muse = Muse()

    async def body(screen, relay):
        await screen.call(b"", noise(9, 20), wake=False)
        assert (await screen.until("end"))["why"] == "nobody spoke"
        assert not muse.calls[0]["heard"]       # 物音は、Muse に送らない
        screen.messages.clear()
        await screen.send(t="call", wake=False)
        await screen.speak(voiced(0.6))
        await screen.send(t="hangup")
        assert (await screen.until("end"))["why"] == "hung up"
        assert relay.calling is None
        screen.messages.clear()
        relay.calling = object()
        await screen.send(t="call", wake=False)
        assert "通話中" in (await screen.until("end"))["error"]
        relay.calling, relay.link.vm_id = None, None
        screen.messages.clear()
        await screen.send(t="call", wake=False)
        assert "つながっていません" in (await screen.until("end"))["error"]
    scenario(state, muse, body)
    assert all(c["ended"] for c in muse.calls)


def test_losing_the_screen_ends_the_call(state):
    muse = Muse()

    async def body(screen, relay):
        await screen.send(t="call", wake=False)
        await screen.speak(voiced(1.0))
        await screen.ws.close()
        for _ in range(100):
            if relay.calling is None and muse.calls and muse.calls[0]["ended"]:
                return
            await asyncio.sleep(0.05)
        pytest.fail("通話が残った")
    scenario(state, muse, body)


class FakeVoices(Voices):
    """声の高さで人を区別する。"""

    def __init__(self, folder):
        super().__init__(folder, "ない")
        self._extractor = object()
        self.data["voices"] = [{"id": "a", "name": "自分", "own": 0.9, "features": [1.0, 0.0]}]

    def embed(self, pcm):
        x = np.frombuffer(pcm, "<i2").astype(float)
        f = np.abs(np.fft.rfft(x))
        hz = np.arange(len(f)) * RATE / len(x)
        a, b = f[(hz > 140) & (hz < 160)].max(), f[(hz > 200) & (hz < 220)].max()
        v = np.array([a, b])
        return v / np.linalg.norm(v)


def test_pairing_is_taken_once(state):
    """PC で済ませた登録を受け取るのは、登録がないときだけ。"""
    new = {"t": "pair", "identity": {"mac": "02:11:22:33:44:55"}, "sdk_token": "mgst_" + "A" * 43,
           "pairing": {**config.load_json(config.PAIRING_FILE), "access_token": "b"}}

    async def body(screen, relay):
        stopped = []
        relay.stop = lambda: stopped.append(1)
        await screen.send(**new)
        assert "もう" in (await screen.until("paired"))["problem"] and not stopped
        config.delete_json(config.PAIRING_FILE)
        for broken in ({"pairing": {}}, {"sdk_token": "x"}, {"identity": None}):
            screen.messages.clear()
            await screen.send(**{**new, **broken})
            assert (await screen.until("paired"))["problem"] and not (state / config.PAIRING_FILE).exists()
        screen.messages.clear()
        await screen.send(**new)
        assert (await screen.until("paired"))["problem"] is None
        await asyncio.sleep(0.7)
        assert stopped and config.pairing_state()[0] == config.VALID and config.sdk_token() == new["sdk_token"]
        assert config.pairing_state()[1]["access_token"] == "b"
    scenario(state, Muse(), body)


def test_only_registered_voices(state):
    muse = Muse()
    voices = FakeVoices(state)

    async def body(screen, relay):
        await screen.send(t="settings", only=True, level=3)
        await screen.call(noise(0.8, 20) + voiced(0.8, hz=210), voiced(6, hz=210))
        assert (await screen.until("end"))["why"] == "other voice"
        assert not screen.last("call") and not muse.calls     # 画面にも出さず、Muse にも送らない
        screen.messages.clear()
        await screen.call(HEY, voiced(1.5) + noise(10, 20))
        assert (await screen.until("end"))["why"] == "answered"
        screen.messages.clear()
        await screen.send(t="settings", only=False, level=5)
        assert (await screen.until("state"))["level"] == 5
        await screen.call(noise(0.8, 20) + voiced(0.8, hz=210), voiced(1.5, hz=210) + noise(10, 20))
        assert (await screen.until("end"))["why"] == "answered"
    scenario(state, muse, body, voices)
    assert len(muse.calls) == 2


def test_anyone_can_talk_unless_asked_otherwise(state):
    (state / "voices.json").write_text('{"only": true, "level": 3, "voices": []}')    # 前の版では、選ばなくてもオンだった
    voices = FakeVoices(state)
    assert not voices.checking and voices.public()["only"] is False
    muse = Muse()

    async def body(screen, relay):
        await screen.call(noise(0.8, 20) + voiced(0.8, hz=210), voiced(1.5, hz=210) + noise(10, 20))
        assert (await screen.until("end"))["why"] == "answered"
    scenario(state, muse, body, voices)


def test_a_pause_keeps_calls_from_muse_and_ends_by_itself(state):
    muse = Muse()

    async def body(screen, relay):
        await screen.send(t="pause", minutes=999)
        assert (await screen.until("paused"))["minutes"] == 30
        await screen.send(t="call", mode="raw", wake=False)
        assert (await screen.until("end"))["why"] == "paused"
        assert not muse.calls
        screen.messages.clear()
        await screen.send(t="pause", minutes=0)
        await screen.until("paused")
        await screen.call(HEY, voiced(1.5) + noise(10, 20))
        assert (await screen.until("end"))["why"] == "answered"
    scenario(state, muse, body)


def test_a_faint_voice_is_made_louder(state):
    """離れた声は -50 dBFS ほどで届く。Muse には、近くの声と同じ大きさで渡す。"""
    muse = Muse()

    async def body(screen, relay):
        await screen.call(noise(0.8, 4) + voiced(0.8, level=60), noise(0.5, 4) + voiced(1.5, level=60, hz=170) + noise(10, 4))
        assert (await screen.until("end"))["why"] == "answered"
        assert "error" not in screen.last("end")
        screen.messages.clear()
        await screen.send(t="call", wake=False)         # mode を送らないのは、前の版の画面
        await screen.send(t="hangup")
        assert "古い版" in (await screen.until("end"))["error"]
        await screen.send(t="missed", score=0.05, rise=3.2, room=-60)
        await screen.send(t="mic", room=-80.04, loudest=-50, gain=22, echo=False, text="x")
        await screen.send(t="recent")
        m = await screen.until("recent")
        assert [r["why"] for r in m["recent"]] == ["answered", "hung up", "missed"]
        await screen.send(t="test", mode="raw")
        await screen.ws.send(b"\1\2" * 100)
        await screen.send(t="tested", mode="raw", heard=3, scores=[0.1, 0.5], room=-70, loudest=-40, gain=12)
        await screen.send(t="test-sound", mode="raw")
        assert (await screen.until("test-sound"))["bytes"] == 200
        assert relay_module.Relay(relay.link, relay.voices).recent[-1]["heard"] == 3       # 動き直しても残る
        os.utime(relay.sound("raw"), (0, 0))
        relay.forget_sounds()
        assert not relay.sound("raw").exists()
        assert m["recent"][0]["gain"] > 20 and "text" not in m["mic"] and m["mic"]["room"] == -80.0
    scenario(state, muse, body)


@pytest.mark.skipif(not MODEL, reason="SPEAKER_MODEL がない")
def test_register_and_match_real_voices(state):
    """本物のモデルで、録音の声を登録し、別の声を断る。"""
    voices = Voices(state, MODEL)
    assert voices.available and not voices.checking
    mine = recording("count.wav")
    seconds = RATE * 2
    parts = [trim(mine[int(i * seconds):int((i + 2) * seconds)]) for i in np.arange(0, 12, 1.0)]
    parts = [p for p in parts if p is not None][:PHRASES]
    assert len(parts) == PHRASES
    assert voices.learn(0, noise(2, 5)) == "声が聞こえませんでした"
    assert not voices.finish("自分")
    assert [voices.learn(i, p) for i, p in enumerate(parts)] == [None] * PHRASES
    assert voices.finish("自分") and not voices.checking      # 登録しても、オンにするまでは、だれの声でも通す
    voices.set(True, 3)
    assert voices.checking
    assert voices.score(parts[2]) > 0.1
    assert voices.score(voiced(2, hz=250)) < -0.1
    again = Voices(state, MODEL)
    assert again.public()["voices"] == voices.public()["voices"] and "features" not in json.dumps(again.public())
    assert (state / "voices.json").stat().st_mode & 0o077 == 0
    voices.remove(voices.data["voices"][0]["id"])
    assert not voices.checking


def test_japanese_endings():
    assert asks("何度にしますか?") and asks("どちらですか。") and not asks("23度にしました。")
    assert promises("確認しますね。") and not promises("できました")


def test_closes_once_understood_even_with_the_television_on():
    for text, stays in (("電気を消して。", False), ("リビングの電気を。", True), ("えーと。", True)):
        t = OneTurn(0.0, -20)
        for i in range(100):
            t.sound(i * 0.02, -20)
        t.heard(2.0, text)
        assert t.open == stays, text


def test_listens_shorter_after_a_question():
    t = OneTurn(0.0, -20)
    t.said = "何度にしますか?"
    t.step(1.0, live=True, answering=True, working=False)
    t.step(2.0, live=True, answering=False, working=False)
    assert t.open
    now = 2.0
    while t.open and now < 20:
        now += 0.02
        t.sound(now, -20)
        t.step(now, live=True, answering=False, working=False)
    assert t.why == "limit" and 7.5 < now < 8.5
    while not t.step(now, live=True, answering=False, working=False):
        now += 0.02
    assert t.why == "no answer" and now < 21


def test_what_counts_as_the_caller():
    t = OneTurn(0.0, -20, -60)
    assert t.voice_db == -30
    assert OneTurn(0.0, -30, -38).voice_db == -34      # 離れた声は、部屋の音で決まる
    for i in range(16):
        t.sound(i * 0.02, -20)
    assert t.holds and not t.loud                      # 「Hey Muse」の終わり
    for i in range(16, 40):
        t.sound(i * 0.02, -20)
    assert not t.holds


def test_a_short_noise_or_only_the_wake_phrase_is_no_request():
    t = OneTurn(0.0, -20, -60)
    for i in range(300):            # 0.3秒の音が、1秒ごとに鳴る
        t.sound(i * 0.02, -22 if i % 50 < 12 else -70)
    assert t.holds
    assert nothing("Hey Muse.") and nothing("Help.") and nothing("ヘイ、ミューズ。")
    assert not nothing("クーラー") and not nothing("Hey Muse 電気消して")
    t.heard(6.0, "Help.")
    assert t.step(6.0, live=True, answering=False, working=False) and t.why == "heard no request"


def test_the_wake_phrase_is_not_sent(state):
    """間をあけて話したときは、用件だけが Muse に届く。"""
    muse = Muse()

    async def body(screen, relay):
        await screen.call(noise(0.8, 20) + voiced(0.9, level=9000), noise(0.6, 20) + voiced(1.5, hz=170) + noise(12, 20))
        assert (await screen.until("end"))["why"] == "answered"
    scenario(state, muse, body)
    heard = np.abs(np.frombuffer(bytes(muse.calls[0]["heard"]), "<i2").astype(int))
    loudest = np.abs(np.frombuffer(voiced(1.5, hz=170), "<i2").astype(int)).max()
    assert heard.max() <= loudest + 200
    assert (heard > 500).sum() > RATE * 0.9


def test_waits_for_the_result_after_a_promise():
    t = OneTurn(0.0, -20)
    for i in range(45):
        t.sound(i * 0.02, -20)
    now = 0.9
    while t.open:
        now += 0.02
        assert not t.step(now, live=True, answering=False, working=False)
    assert t.why == "pause" and now < 2.3
    t.said = "確認しますね"
    t.step(now, live=True, answering=True, working=False)
    t.step(now + 1, live=True, answering=False, working=False)
    assert not t.step(now + 10, live=True, answering=False, working=False)
    assert t.step(now + 17, live=True, answering=False, working=False)
