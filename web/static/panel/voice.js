// 声のやり取り。画面には触れない。ネイティブの殻に移すときは、audio.js と wake-word.js の代わりを渡せばよい。
// 中継との取り決めは voice/relay/README.md にある。

import { Audio, Gain, Resampler, decibels, toInt16 } from "./audio.js";
import { WakeWord, WAKE_RATE } from "./wake-word.js";

const MUSE_RATE = 24000;
const REPORT_MS = 60_000;
const BEFORE_SECONDS = 1.8; // 検出より前にさかのぼって送る長さ。声の判定に「Hey Muse」が要る

// 出来事: change(状態が変わった)、call({state})、heard(文)、said(文)、end({why, error})、enrolled({index, problem})、level(大きさ)
export class Voice extends EventTarget {
  problem = "";      // 声を使えない理由
  server = null;     // 中継の状態。つながっていなければ null
  on = false;        // マイクを開いている
  #calling = false;
  #enrolling = false;
  #recent = [];
  #retry = 1000;
  gain = new Gain();

  constructor({ audio = Audio, wakeWord = WakeWord } = {}) {
    super();
    this.audio = new audio((x, rate) => this.#hear(x, rate), (reason) => this.#stopped(reason));
    this.WakeWord = wakeWord;
  }

  get calling() { return this.#calling; }
  get blocked() { return this.on && this.audio.blocked; }

  // 中継につなぐ。切れたら、間を空けてつなぎ直す
  connect() {
    const ws = new WebSocket(new URL("/api/voice", location.href.replace(/^http/, "ws")));
    ws.binaryType = "arraybuffer";
    ws.onmessage = ({ data }) => (typeof data === "string" ? this.#message(JSON.parse(data)) : this.audio.context && this.audio.play(data));
    ws.onclose = () => {
      this.server = null;
      if (this.#calling) this.#ended({ why: "lost", error: "NAS との接続が切れました" });
      this.#emit("change");
      setTimeout(() => this.connect(), this.#retry);
      this.#retry = Math.min(this.#retry * 2, 30_000);
    };
    this.ws = ws;
  }

  // マイクを開き、「Hey Muse」を待ち始める
  async start() {
    if (this.on || this.starting) return;
    this.starting = true;
    this.problem = "";
    this.#emit("change");
    try {
      await this.audio.start();
      this.on = true;
      this.wake = null;
      try {
        this.wake = await this.WakeWord.load();
        this.wake.onMissed = (numbers) => this.#send({ t: "missed", ...numbers });
      } catch (err) { this.problem = err.message; } // 押して話すことはできる
    } catch (err) {
      this.problem = err.message;
    }
    this.starting = false;
    this.#emit("change");
  }

  stop() {
    this.hangup();
    this.audio.stop();
    this.on = false;
    this.#emit("change");
  }

  resume() { if (this.on) this.audio.resume(); }

  // 押して話し始める。このときは、登録した声かどうかを確かめない
  call(wake = null) {
    if (this.#calling || !this.on) return;
    if (!this.server) return this.#ended({ why: "lost", error: "NAS につながっていません" });
    this.#calling = true;
    const before = wake ? this.#recent : [];
    this.#send({ t: "call", wake: !!wake, ...wake, before: before.reduce((n, b) => n + b.byteLength, 0), latency: this.audio.latency });
    before.forEach((b) => this.ws.send(b));
    this.#recent = [];
  }

  hangup() { if (this.#calling) this.#send({ t: "hangup" }); }

  // ---- 声の登録 ----

  enroll(index) { this.#enrolling = true; this.#send({ t: "enroll", index }); }
  enrolled() { this.#enrolling = false; this.#send({ t: "enrolled" }); this.wake?.reset(); }
  cancelEnroll() { this.#enrolling = false; this.#send({ t: "enroll-cancel" }); this.wake?.reset(); }
  save(name) { this.#send({ t: "enroll-save", name }); }
  remove(id) { this.#send({ t: "remove", id }); }
  settings(only, level) { this.#send({ t: "settings", only, level }); }

  // ----

  #send(m) { if (this.ws?.readyState === WebSocket.OPEN) this.ws.send(JSON.stringify(m)); }
  #emit(name, detail) { this.dispatchEvent(new CustomEvent(name, { detail })); }

  #message(m) {
    if (m.t === "state") {
      this.#retry = 1000;
      this.server = m;
      this.#emit("change");
    } else if (m.t === "end") this.#ended(m);
    else if (m.t === "flush") this.audio.flush();
    else this.#emit(m.t, m);
  }

  #ended(m) {
    this.#calling = false;
    this.wake?.reset();
    this.#emit("end", m);
  }

  #stopped(reason) {
    this.on = false;
    this.problem = reason;
    if (this.#calling) this.hangup();
    this.#emit("change");
    if (!document.hidden) setTimeout(() => this.start(), 2000);
  }

  // 1分ごとに、マイクの音の大きさだけを知らせる。声が届かない理由を、離れた所から調べるため
  #report(raw) {
    this.loudest = Math.max(this.loudest ?? -120, decibels(raw));
    const now = performance.now();
    if (now - (this.reported ?? 0) < REPORT_MS) return;
    this.reported = now;
    this.#send({ t: "mic", room: this.gain.room, loudest: this.loudest, gain: this.gain.db, ...this.audio.settings });
    this.loudest = undefined;
  }

  #hear(raw, rate) {
    if (!this.#calling && !this.#enrolling) {     // 話している間は変えない
      const by = this.gain.learn(raw);
      if (by) this.wake?.shift(by);
    }
    this.#report(raw);
    const x = this.gain.run(raw);
    if (this.rate !== rate) {
      this.rate = rate;
      this.toMuse = new Resampler(rate, MUSE_RATE);
      this.toWake = new Resampler(rate, WAKE_RATE);
    }
    const pcm = toInt16(this.toMuse.run(x));
    const forWake = this.toWake.run(x);
    if (this.#enrolling) {
      this.#emit("level", Math.sqrt(x.reduce((s, v) => s + v * v, 0) / x.length));
      if (this.ws?.readyState === WebSocket.OPEN) this.ws.send(pcm);
      return;
    }
    if (this.#calling) {
      this.ws.send(pcm);
      return;
    }
    this.#recent.push(pcm);
    const longest = BEFORE_SECONDS * MUSE_RATE * 2;
    for (let n = this.#recent.reduce((s, b) => s + b.byteLength, 0); n > longest;) n -= this.#recent.shift().byteLength;
    try {
      const wake = this.wake?.feed(forWake);
      if (wake) this.call(wake);
    } catch (err) {
      this.wake = null;
      this.problem = err.message;
      this.#emit("change");
    }
  }
}
