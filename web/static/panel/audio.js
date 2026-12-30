// マイクとスピーカー。標準の Web Audio だけを使い、iPad の型番や iPadOS の版には頼らない。

const CUSHION = 0.15;
const SILENT_MS = 4000; // マイクの音がこれだけ来なければ、止まったとみなす

// 標本化周波数を変える。続けて渡した音は、つなぎ目なく変わる。
export class Resampler {
  constructor(from, to, width = 12) {
    const gcd = (a, b) => (b ? gcd(b, a % b) : a);
    const g = gcd(from, to);
    this.up = to / g; this.down = from / g;
    this.same = this.up === this.down;
    const cutoff = Math.min(1, to / from) * 0.94;
    this.half = Math.ceil(width / cutoff);
    this.taps = this.half * 2;
    this.table = new Float32Array(this.up * this.taps);
    for (let p = 0; p < this.up; p++) {
      let sum = 0;
      for (let k = 0; k < this.taps; k++) {
        const x = k - this.half + 1 - p / this.up;
        const w = Math.abs(x) >= this.half ? 0 : 0.42 + 0.5 * Math.cos(Math.PI * x / this.half) + 0.08 * Math.cos(2 * Math.PI * x / this.half);
        const s = x === 0 ? 1 : Math.sin(Math.PI * x * cutoff) / (Math.PI * x * cutoff);
        sum += this.table[p * this.taps + k] = s * w;
      }
      for (let k = 0; k < this.taps; k++) this.table[p * this.taps + k] /= sum;
    }
    this.rest = new Float32Array(this.taps - 1);
    this.pos = 0; this.phase = 0;
  }

  run(input) {
    if (this.same) return input;
    const x = new Float32Array(this.rest.length + input.length);
    x.set(this.rest); x.set(input, this.rest.length);
    const out = [];
    let { pos, phase } = this;
    while (pos + this.taps <= x.length) {
      let y = 0;
      for (let k = 0, t = phase * this.taps; k < this.taps; k++) y += x[pos + k] * this.table[t + k];
      out.push(y);
      phase += this.down;
      pos += Math.floor(phase / this.up);
      phase %= this.up;
    }
    const keep = Math.min(pos, x.length);
    this.rest = x.slice(keep);
    this.pos = pos - keep; this.phase = phase;
    return Float32Array.from(out);
  }
}

export const toInt16 = (x) => Int16Array.from(x, (v) => Math.max(-1, Math.min(1, v)) * 32767);

export class Audio {
  // onBlock(音, 標本化周波数) は約 20 ミリ秒ごと、onStop(理由) は続けられなくなったときに呼ぶ
  constructor(onBlock, onStop) { Object.assign(this, { onBlock, onStop }); }

  async start() {
    if (!isSecureContext || !navigator.mediaDevices?.getUserMedia) throw new Error("https:// のアドレスで開くと声を使えます");
    if (!self.AudioWorkletNode) throw new Error("この iPadOS では声を使えません");
    try {
      // 音量の自動調整が入ると、静かになったときにテレビの音が持ち上がり、呼んだ人の声と区別できなくなる。
      // 返事を鳴らしている間はマイクを閉じるので、エコーを消す処理も要らない。
      this.stream = await navigator.mediaDevices.getUserMedia({
        audio: { echoCancellation: false, noiseSuppression: false, autoGainControl: false, channelCount: 1 },
      });
    } catch (err) {
      throw new Error(err.name === "NotAllowedError" ? "マイクの使用が許可されていません" : "マイクを使えません");
    }
    try {
      this.context = new AudioContext({ latencyHint: "interactive" });
      await this.context.audioWorklet.addModule("audio-worklet.js");
      const mic = new AudioWorkletNode(this.context, "mic", { numberOfOutputs: 1 });
      this.speaker = new AudioWorkletNode(this.context, "speaker", { numberOfInputs: 0, outputChannelCount: [2], processorOptions: { cushion: CUSHION } });
      this.context.createMediaStreamSource(this.stream).connect(mic);
      mic.connect(this.context.destination); // つながないと動かないブラウザがある。出るのは無音
      this.speaker.connect(this.context.destination);
      this.at = performance.now();
      mic.port.onmessage = ({ data }) => { this.at = performance.now(); this.onBlock(data, this.context.sampleRate); };
      this.fromMuse = new Resampler(24000, this.context.sampleRate);
      this.context.resume();
      this.stream.getAudioTracks()[0].addEventListener("ended", () => this.fail("マイクが止まりました"));
      this.watch = setInterval(() => {
        if (document.hidden) { this.at = performance.now(); return; }
        if (this.context.state !== "running") this.context.resume(); // 電話や Siri に取られたあと
        if (performance.now() - this.at > SILENT_MS) this.fail("マイクの音が届いていません");
      }, 1000);
    } catch (err) {
      this.stop();
      throw err;
    }
  }

  // 触るまで音を使えないブラウザがある
  resume() { this.context?.resume(); }
  get blocked() { return this.context?.state === "suspended"; }
  get latency() { return CUSHION + (this.context?.outputLatency || this.context?.baseLatency || 0.05); }

  play(bytes) {
    const x = Float32Array.from(new Int16Array(bytes), (v) => v / 32768);
    const y = this.fromMuse.run(x);
    this.speaker.port.postMessage(y, y === x ? [] : [y.buffer]);
  }
  flush() { this.speaker?.port.postMessage(null); }

  fail(reason) { this.stop(); this.onStop(reason); }
  stop() {
    clearInterval(this.watch);
    this.stream?.getTracks().forEach((t) => t.stop());
    this.context?.close().catch(() => {});
    this.stream = this.context = this.speaker = undefined;
  }
}
