"""model.f32 を、端末で使う int8 の重み(detector.h の形)にする。

  python pack.py 結果のフォルダ 出力.bin
"""
import json
import struct
import sys
from pathlib import Path

import numpy as np


def main(src, out):
    meta = json.loads((Path(src) / "model.json").read_text())
    n, raw, at = meta["width"], np.fromfile(Path(src) / "model.f32", "<f4"), 0

    def take(*shape):
        nonlocal at
        size = int(np.prod(shape))
        at += size
        return raw[at - size:at].reshape(shape)

    def small(w):
        """出力ごとに、いちばん大きい重みを 127 にする"""
        scale = np.maximum(np.abs(w).max(1), 1e-9) / 127
        return scale.astype("<f4"), np.rint(w / scale[:, None]).astype(np.int8)
    b = b"HMD1" + struct.pack("<I", n)
    scale, w = small(take(n, 40, meta["first"]).transpose(0, 2, 1).reshape(n, -1))      # [出力][時間][入力]
    b += (scale / 128).tobytes() + take(n).tobytes() + w.tobytes()                      # 入力は 1/128
    for k in meta["kernels"]:
        scale, w = small(take(n, k))
        w = w.T.tobytes()
        b += scale.tobytes() + w + b"\0" * (-len(w) % 4)
        scale, w = small(take(n, n))
        b += scale.tobytes() + take(n).tobytes() + w.tobytes()
    scale, w = small(take(1, n))
    b += scale.tobytes() + take(1).tobytes() + w.tobytes()
    assert at == len(raw)
    Path(out).write_bytes(b)
    print(len(b), "バイト")


if __name__ == "__main__":
    main(*sys.argv[1:])
