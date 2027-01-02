"""画面の通しの試験(panel.cjs)でマイクに入れる音を、合成音声で作る。

使い方: mics.py <piper の en_US-libritts_r-medium.onnx> <作業フォルダ>。piper-tts 1.3.0 と numpy で動く。
"""
import sys
import wave
from pathlib import Path

import numpy as np
from piper import PiperVoice, SynthesisConfig

RATE = 48000
SAY = ["Hey Muse.", "", "Hey Muse, set the heater to twenty three degrees.", "Hey Muse, what is on television tonight?",
       "Hey Muse, good morning.", "Hey Muse, make it a little brighter in here.", "Hey Muse, stop the music.",
       "Hey Muse, what time is it now?"]
ME, OTHER = 0, 28       # 声の番号
rng = np.random.default_rng(1)
piper, out = PiperVoice.load(sys.argv[1]), Path(sys.argv[2])


def voice(speaker, k, level=0.4):
    how = SynthesisConfig(speaker_id=speaker, length_scale=1.0 + 0.08 * ((k * 3) % 5 - 2))
    x = np.concatenate([a.audio_float_array for a in piper.synthesize(SAY[k], how)])
    rate = piper.config.sample_rate
    y = np.interp(np.arange(int(len(x) * RATE / rate)) * rate / RATE, np.arange(len(x)), x)
    return y * level / abs(y).max()


def quiet(seconds):
    return np.zeros(int(RATE * seconds))


def save(name, *parts):
    x = np.concatenate(parts)
    x = np.clip(x + rng.normal(size=len(x)) * 2e-4, -1, 1)
    with wave.open(str(out / f"mic-{name}.wav"), "wb") as w:
        w.setparams((1, 2, RATE, 0, "NONE", ""))
        w.writeframes((x * 32767).astype("<i2").tobytes())


def without_wake(speaker, k, level):
    return voice(speaker, k, level)[int(RATE * 0.75):]


out.mkdir(parents=True, exist_ok=True)
tv = np.concatenate([without_wake(s, k, 0.12) for s in (35, 56, 70) for k in (7, 3, 4)])
request = voice(ME, 2)
over = tv.copy()
over[:len(request)] += request
save("call", quiet(5), over, tv, quiet(20))
save("clean", quiet(8), over, tv, quiet(20))
save("tv", quiet(5), *[without_wake(s, 7, 0.2) for s in (21, 28, 35, 42, 49, 56, 63)], quiet(5))
save("lost", quiet(60))
save("broken", quiet(20))
phrases = [part for k in (0, 3, 4, 5, 6, 7) for part in (voice(ME, k), quiet(1.9))]
save("match", quiet(6.5), *phrases, quiet(5), voice(OTHER, 2), quiet(5), voice(ME, 2), quiet(25))
hey = voice(ME, 0)
save("compare", *[part for _ in range(25) for part in (hey, quiet(3 - len(hey) / RATE))])
