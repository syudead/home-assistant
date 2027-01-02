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

export const toInt16 = (x) => Int16Array.from(x, (v) => Math.round(Math.max(-1, Math.min(1, v)) * 32767));

export const decibels = (x) => 10 * Math.log10(x.reduce((s, v) => s + v * v, 0) / x.length + 1e-12);

// マイクの音を、静かなときの大きさを目安に大きくする。
// iPad のブラウザから届く音はとても小さく、そのまま 16 ビットにすると、離れた声は粗くなって検出器に届かない。
// ゆっくりしか変えないので、近い声と遠いテレビの差はそのまま残る。
export class Gain {
  static ROOM = -58;        // 静かなときを、この大きさにする
  static LOUD = -14;        // 大きい声でも、これを超えないようにする
  static STEP_DB = 4;       // これより小さい違いでは変えない
  #sum = []; #rooms = [];

  // voice は、いちばん大きい声の見込み(dBFS)。まだ声を聞いていなくても、次の声がつぶれないようにする
  constructor(voice) {
    this.voice = this.loudest = voice;
    this.db = Math.min(20, Gain.LOUD - voice);
  }

  // 20 ミリ秒ほどの音から、静かなときと、大きい声の大きさを覚える。大きさを変えたら、その差(dB)を返す
  learn(x) {
    const now = decibels(x);
    this.loudest = Math.max(now, this.voice, this.loudest - 0.0002);     // 1分で 0.6 dB ずつ忘れる
    this.#sum.push(now);
    const over = Gain.LOUD - this.loudest - this.db;
    if (over < -1 && this.db > 0) return this.#change(this.db + over);      // 大きい声は、つぶれる前にすぐ下げる
    if (this.#sum.length < 25) return 0;
    this.#rooms.push(this.#sum.reduce((a, b) => a + b) / this.#sum.length);
    this.#sum = [];
    if (this.#rooms.length > 60) this.#rooms.shift();
    if (this.#rooms.length < 3) return 0;
    this.room = [...this.#rooms].sort((a, b) => a - b)[Math.floor(this.#rooms.length / 5)];
    const db = Math.min(Gain.ROOM - this.room, Gain.LOUD - this.loudest);
    return Math.abs(Math.max(0, db) - this.db) < Gain.STEP_DB ? 0 : this.#change(db);
  }

  #change(db) {
    const before = this.db;
    this.db = Math.max(0, db);
    return this.db - before;
  }

  // 大きすぎるところは、つぶさずに丸める
  run(x) {
    const k = 10 ** (this.db / 20);
    return x.map((v) => { const y = v * k, a = Math.abs(y); return a < 0.6 ? y : Math.sign(y) * (0.6 + 0.4 * Math.tanh((a - 0.6) / 0.4)); });
  }
}

// マイクの音の受け取り方。clean は、通話アプリと同じ iPad の処理(雑音とエコーを消し、声を大きくする)を通す。raw は何もしない。
// どちらがよく聞こえるかは、部屋と iPad で変わり、ここでは決められない。画面の「聞こえ方を調べる」で比べて選ぶ。
// voice は、それぞれで届く大きい声の見込み(dBFS)。
export const MODES = {
  clean: { voice: -30, echoCancellation: true, noiseSuppression: true, autoGainControl: true },
  raw: { voice: -50, echoCancellation: false, noiseSuppression: false, autoGainControl: false },
};

export class Audio {
  // onBlock(音, 標本化周波数) は約 20 ミリ秒ごと、onStop(理由) は続けられなくなったときに呼ぶ
  constructor(onBlock, onStop) { Object.assign(this, { onBlock, onStop }); }

  // label は使うマイクの名前。つながっていなければ、ブラウザが選んだものを使う。Safari の deviceId は開くたびに変わるので、名前で覚える
  async start(mode, label = "") {
    if (!isSecureContext || !navigator.mediaDevices?.getUserMedia) throw new Error("https:// のアドレスで開くと声を使えます");
    if (!self.AudioWorkletNode) throw new Error("この iPadOS では声を使えません");
    try {
      const { voice, ...processing } = MODES[mode];
      const open = (more) => navigator.mediaDevices.getUserMedia({ audio: { ...processing, channelCount: 1, ...more } });
      this.stream = await open();
      const wanted = label && label !== this.label && (await this.microphones()).find((d) => d.label === label);
      if (wanted) {       // 名前は、一度マイクを開くまで分からない
        this.stream.getTracks().forEach((t) => t.stop());
        try { this.stream = await open({ deviceId: { exact: wanted.deviceId } }); } catch { this.stream = await open(); }
      }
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
      const { context } = this;
      mic.port.onmessage = ({ data }) => {
        if (context !== this.context) return;      // 止めたあとに届いた分
        this.at = performance.now();
        this.onBlock(data, context.sampleRate);
      };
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
  get label() { return this.stream?.getAudioTracks()[0]?.label ?? ""; }
  async microphones() {
    const all = (await navigator.mediaDevices.enumerateDevices()).filter((d) => d.kind === "audioinput" && d.label);
    return all.filter((d, i) => all.findIndex((o) => o.label === d.label) === i);
  }

  // ブラウザが頼んだとおりに音を渡しているかを、あとで調べるため
  get settings() {
    const { echoCancellation, noiseSuppression, autoGainControl } = this.stream?.getAudioTracks()[0]?.getSettings() ?? {};
    return { echo: echoCancellation, noise: noiseSuppression, auto: autoGainControl, rate: this.context?.sampleRate };
  }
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
