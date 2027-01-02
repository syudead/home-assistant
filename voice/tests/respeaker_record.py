"""PC につないだ reSpeaker の音を、そのまま録る。音は出さず、外へも送らない。

  python respeaker_record.py 秒数 出力.wav
"""
import sys
import wave

import sounddevice as sd

RATE = 16000


def main():
    seconds, out = int(sys.argv[1]), sys.argv[2]
    found = [i for i, d in enumerate(sd.query_devices()) if "respeaker" in d["name"].lower() and d["max_input_channels"] >= 2
             and sd.query_hostapis(d["hostapi"])["name"] == "Windows WASAPI"]
    if not found:
        raise SystemExit("reSpeaker が見つかりません")
    dev = sd.query_devices(found[0])
    channels = int(dev["max_input_channels"])
    print(dev["name"], channels, "ch", dev["default_samplerate"], flush=True)
    lost = []
    with wave.open(out, "wb") as w:
        w.setparams((channels, 2, RATE, 0, "NONE", ""))

        def take(data, frames, when, status):
            if status:
                lost.append(str(status))
            w.writeframes(bytes(data))

        with sd.RawInputStream(samplerate=RATE, device=found[0], channels=channels, dtype="int16", callback=take,
                               extra_settings=sd.WasapiSettings(auto_convert=True)):
            print("録音中", flush=True)
            sd.sleep(seconds * 1000)
    print("終わり", "取りこぼし", len(lost))


if __name__ == "__main__":
    main()
