"""学習に使っていない声で、検出器が気づく割合と、関係ない話に反応する回数を比べる。

  python compare.py stream 一覧.txt 出力の頭 番号 分け数   # 関係ない話をつなげて、特徴と大きさにする
  python compare.py mixes meta.json フォルダ 出力の頭      # 「Hey Muse」入りの音を特徴にする

一覧からは、make_data.py が学習に使ったもの(FLEURS の train のうち、確認用の3割以外)を除く。
"""
import hashlib
import json
import sys
from pathlib import Path

import numpy as np
import soundfile as sf

RATE, HOLD = 16000, 300


def features(x):
    from pymicro_features import MicroFrontend
    f, raw, at, out = MicroFrontend(), np.clip(x * 32767, -32768, 32767).astype("<i2").tobytes(), 0, []
    while at + 320 <= len(raw):
        got = f.process_samples(raw[at:at + 320])
        at += got.samples_read * 2
        if got.features:
            out.append(got.features)
    return np.clip(np.rint(np.asarray(out, np.float32) * (255 / 26)), 0, 255).astype(np.uint8)


def unseen(path):
    return "/train/" not in path or int(hashlib.md5(Path(path).name.encode()).hexdigest(), 16) % 1000 < HOLD


def stream(listing, out, part, parts):
    rng = np.random.default_rng(7)
    files = [f for f in Path(listing).read_text().split() if unseen(f)]
    rng.shuffle(files)
    rng, program, pieces = np.random.default_rng(100 + part), -40.0, []
    for f in files[part::parts]:
        x, rate = sf.read(f, dtype="float32")
        e = np.convolve(x ** 2, np.ones(1600) / 1600, "same")
        loud = np.flatnonzero(e > e.max() * 10 ** -2.5)
        x = x[loud[0]:loud[-1] + 1]
        if rng.random() < .05:
            program = -24 - rng.random() * 24
        x = x * 10 ** ((program + (rng.random() - .5) * 6) / 20) / np.sqrt(e.max())
        gap = .15 + rng.random() * .8 if rng.random() < .8 else 1 + rng.random() * 9
        pieces += [np.zeros(int(gap * RATE), np.float32), x]
    x = np.concatenate(pieces)
    x = x + rng.standard_normal(len(x), np.float32) * 10 ** (-60 / 20)
    sf.write(f"{out}.{part}.wav", x, RATE, "PCM_16")
    np.save(f"{out}.{part}.npy", features(x))
    print(part, round(len(x) / RATE / 3600, 2), "時間")


def mixes(meta, folder, out):
    fs, kept = [], []
    for m in json.loads(Path(meta).read_text()):
        if m[4] != "なし":
            continue
        x, _ = sf.read(f"{folder}/{m[0]}.wav", dtype="float32")
        f = features(x)
        fs.append(f[:len(f) // 3 * 3])
        kept.append([*m, len(f) // 3])
    np.save(f"{out}.npy", np.concatenate(fs))
    Path(f"{out}.json").write_text(json.dumps(kept, ensure_ascii=False))


if __name__ == "__main__":
    what, *rest = sys.argv[1:]
    if what == "stream":
        stream(rest[0], rest[1], int(rest[2]), int(rest[3]))
    else:
        mixes(*rest)
