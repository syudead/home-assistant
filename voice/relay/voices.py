"""登録した声かどうかを判定する。

モデルは 3D-Speaker の CAM++(Apache License 2.0)。声の特徴(192個の数字)だけを保存し、録音は残さない。
短い声での判定なので、よく似た声は通ることがある。鍵の代わりにはならない。
"""
import json
import os
import secrets
import threading
from pathlib import Path

import numpy as np

RATE = 24000
MODEL_RATE = 16000
PHRASES = 6
# 判定の厳しさ 1〜5。登録した6言どうしの近さから、これだけ離れるまでを本人とみなす。近さはマイクや部屋で変わるので、
# 決まった値とは比べない。合成音声26人で試すと、標準の 0.18 では、本人を断ることはほぼなく、別人の約5%を通した。
MARGINS = (0.30, 0.24, 0.18, 0.13, 0.08)
LOWEST, HIGHEST = 0.36, 0.66
# 離れた声は、響きと雑音で本人でも似なくなる。声と部屋の音の差が CLEAR_DB より小さければ、その分だけ緩める。
# 別人の声も同じだけ似なくなるので、通す割合はあまり変わらない。響きを付けた合成音声22人で、3m 相当の本人を通した割合は
# 91% → 100%(別人は 1% → 約10%)、5m 相当では 59% → 100%(別人は約13%)。
CLEAR_DB, FAR_DB, FAR_MARGIN = 28.0, 13.0, 0.18
FAR_LOWEST = 0.25
DEFAULT_LEVEL = 3


class Voices:
    def __init__(self, folder, model):
        self._path = Path(folder) / "voices.json"
        self._lock = threading.Lock()
        self._extractor = None
        self._problem = None
        self._draft = {}
        # だれの声でも使えるのが初めの動き。以前の "only" は、選ばなくてもオンだったので読まない
        self.data = {"registered_only": False, "level": DEFAULT_LEVEL, "voices": []}
        try:
            self.data.update(json.loads(self._path.read_text(encoding="utf-8")))
            self.data.pop("only", None)
        except FileNotFoundError:
            pass
        try:
            import sherpa_onnx
            self._extractor = sherpa_onnx.SpeakerEmbeddingExtractor(
                sherpa_onnx.SpeakerEmbeddingExtractorConfig(model=str(model), num_threads=1))
        except Exception as exc:       # この CPU 用の部品がないときなど。声の判定だけが使えなくなる
            self._problem = type(exc).__name__

    @property
    def available(self):
        return self._extractor is not None

    @property
    def checking(self):
        """登録した声だけに反応するか。まだ誰も登録していなければ、誰の声でも通す。"""
        return self.available and self.data["registered_only"] and bool(self.data["voices"])

    def _limit(self, voice, above_room):
        far = min(1.0, max(0.0, (CLEAR_DB - above_room) / (CLEAR_DB - FAR_DB)))
        return min(HIGHEST, max(LOWEST + (FAR_LOWEST - LOWEST) * far,
                                voice["own"] - MARGINS[self.data["level"] - 1] - FAR_MARGIN * far))

    def public(self):
        return {"match": self.available, "only": self.data["registered_only"], "level": self.data["level"],
                "voices": [{"id": v["id"], "name": v["name"]} for v in self.data["voices"]]}

    def _save(self):
        temporary = self._path.with_suffix(".tmp")
        fd = os.open(temporary, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
        with open(fd, "w", encoding="utf-8") as f:
            json.dump(self.data, f, ensure_ascii=False)
        os.replace(temporary, self._path)

    def embed(self, pcm):
        """24 kHz モノラルの 16 ビットの音から、声の特徴を求める。"""
        x = to_model_rate(np.frombuffer(pcm, "<i2").astype(np.float32) / 32768)
        x = x * (0.5 / max(1e-3, float(np.abs(x).max(initial=0))))
        with self._lock:
            stream = self._extractor.create_stream()
            stream.accept_waveform(MODEL_RATE, x)
            stream.input_finished()
            e = np.array(self._extractor.compute(stream), dtype=np.float32)
        return e / max(1e-6, float(np.linalg.norm(e)))

    def score(self, pcm, above_room=CLEAR_DB):
        """登録した声と、どれだけ余裕を持って同じと言えるか。0 以上なら登録した声とみなす。above_room は、声が部屋の音より何 dB 大きいか。"""
        e = self.embed(pcm)
        return max((float(np.dot(e, np.array(v["features"], np.float32))) - self._limit(v, above_room) for v in self.data["voices"]),
                   default=-1.0)

    # ---- 登録 ----

    def learn(self, index, pcm):
        """登録の1言。うまく録れていなければ、理由を返す。"""
        if not 0 <= index < PHRASES:
            return "番号が違います"
        spoken = trim(pcm)
        if spoken is None:
            return "声が聞こえませんでした"
        if index == 0:
            self._draft = {}
        e = self.embed(spoken)
        others = [v for i, v in self._draft.items() if i != index]
        if others and max(float(np.dot(e, v)) for v in others) < LOWEST:
            return "ほかの音が混ざったようです"
        self._draft[index] = e
        return None

    def finish(self, name):
        if len(self._draft) < PHRASES:
            return False
        each = np.array(list(self._draft.values()))
        rest = each.sum(axis=0) - each
        own = float(np.mean((each * rest).sum(axis=1) / np.linalg.norm(rest, axis=1)))   # 1言と、残りの5言との近さ
        mean = each.mean(axis=0)
        mean /= np.linalg.norm(mean)
        self._draft = {}
        self.data["voices"].append({"id": secrets.token_hex(4), "name": name, "own": round(own, 3),
                                    "features": [round(float(x), 5) for x in mean]})
        self._save()
        return True

    def remove(self, voice_id):
        self.data["voices"] = [v for v in self.data["voices"] if v["id"] != voice_id]
        self._save()

    def set(self, only, level):
        self.data["registered_only"] = bool(only)
        self.data["level"] = min(len(MARGINS), max(1, int(level)))
        self._save()


_t = np.arange(-48, 49)
_LOWPASS = (np.sinc(_t * 0.31) * np.blackman(len(_t))).astype(np.float32)
_LOWPASS *= 2 / _LOWPASS.sum()


def to_model_rate(x):
    """24 kHz を 16 kHz にする。sherpa-onnx に任せると、そのたびに記録へ書き出す。"""
    up = np.zeros(len(x) * 2, dtype=np.float32)
    up[::2] = x
    return np.convolve(up, _LOWPASS, "same")[::3].astype(np.float32) if len(x) > 48 else x


def levels_db(pcm):
    """20ms ごとの大きさ(dBFS)。"""
    x = np.frombuffer(pcm, "<i2").astype(np.float32)
    n = RATE // 50
    x = x[:len(x) // n * n].reshape(-1, n)
    return 20 * np.log10(np.maximum(np.sqrt((x ** 2).mean(axis=1)) / 32768, 1e-5)) if len(x) else np.zeros(0)


def trim(pcm, below=25.0, least=0.4):
    """声のある所だけを切り出す。声が短すぎれば None。"""
    db = levels_db(pcm)
    if not len(db) or db.max() < -66:      # iPad のマイクの音は小さい
        return None
    loud = np.flatnonzero(db > max(db.max() - below, np.percentile(db, 10) + 6 if db.max() < -50 else -55))
    if len(loud) < least * 50:
        return None
    n = RATE // 50 * 2
    return pcm[max(0, loud[0] - 5) * n:(loud[-1] + 6) * n]
