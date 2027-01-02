# 「Hey Muse」の検出器を学習する

SDK の検出器は英語の合成音声だけで学習されていて、テレビがついていると気づきにくい。日本語の読み、高い声、テレビの声や音楽を重ねた音を加えて、端末で動く小さな検出器を作り直す。

1. `make_voices.py`: 合成音声で「Hey Muse」と似た言葉を作る
2. `make_data.py`: テレビの声、音楽、響きを重ね、端末と同じ特徴にする
3. `train.py`: 学習し、重み `model.f32` を書き出す

必要なもの: Python 3.12、torch(CUDA)、numpy、scipy、soundfile、pymicro-features、piper-tts、kokoro-onnx。

使う音: [Piper の LibriTTS-R](https://huggingface.co/rhasspy/piper-voices)(CC BY 4.0)、[Irodori-TTS](https://github.com/Aratako/Irodori-TTS)(MIT。声の見本は使わず、実在の人の声はまねない)、[Kokoro](https://github.com/thewh1teagle/kokoro-onnx)(Apache-2.0)、[FLEURS](https://huggingface.co/datasets/google/fleurs)(CC BY 4.0)、[LibriSpeech](https://www.openslr.org/12)(CC BY 4.0)、[MUSAN](https://www.openslr.org/17)(CC BY 4.0)、[部屋の響き](https://www.openslr.org/28)(Apache-2.0)。

家の人の録音は学習に使わない。Windows の声と FLEURS の test も、比べるときだけに使う。

端末に入る重みは `models/own_wake.bin`(`models/D` を `pack.py` に通したもの)。端末では SDK の検出器と合わせて使う([own_wake.h](../watcher/own_wake.h))。
