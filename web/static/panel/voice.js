// 声のやり取り。画面には触れない。ネイティブの殻に移すときは、audio.js と wake-word.js の代わりを渡せばよい。
// 中継との取り決めは voice/relay/README.md にある。

import { Audio, Gain, MODES, Resampler, decibels, toInt16 } from "./audio.js";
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
  #test = null;      // 聞こえ方を調べている間だけ
  mode = MODES[localStorage.getItem("mic-mode")] ? localStorage.getItem("mic-mode") : "raw";
  wanted = localStorage.getItem("mic-label") ?? "";   // 選んだマイクの名前
  microphones = [];  // つながっているマイクの名前
  metering = false;  // 画面に音の大きさを出している間だけ true

  constructor({ audio = Audio, wakeWord = WakeWord } = {}) {
    super();
    this.audio = new audio((x, rate) => this.#hear(x, rate), (reason) => this.#stopped(reason));
    this.WakeWord = wakeWord;
    navigator.mediaDevices?.addEventListener?.("devicechange", () => this.plugged());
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
      await this.#open(this.mode);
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

  async #open(mode) {
    this.gain = new Gain(MODES[mode].voice);
    this.rate = undefined;
    await this.audio.start(mode, this.wanted);
    this.microphones = (await this.audio.microphones()).map((d) => d.label);
  }

  get microphone() { return this.audio.label; }

  // 別のマイクにする。つないだときと外したときも、選んであるマイクに合わせる
  async pick(label) {
    this.wanted = label;
    localStorage.setItem("mic-label", label);
    await this.#reopen();
  }
  async plugged() {
    if (!this.on || this.#test || this.#enrolling) return;
    const now = (await this.audio.microphones()).map((d) => d.label);
    if (now.join("\n") === this.microphones.join("\n")) return;
    this.microphones = now;
    if (now.includes(this.wanted) ? this.microphone !== this.wanted : !now.includes(this.microphone)) await this.#reopen();
    this.#emit("change");
  }

  // マイクの受け取り方を変える
  async use(mode) {
    this.mode = mode;
    localStorage.setItem("mic-mode", mode);
    await this.#reopen();
  }

  async #reopen() {
    this.#emit("change");
    if (!this.on) return;
    this.hangup();
    this.audio.stop();
    this.on = false;
    await this.start();
  }

  // 「Hey Muse」を何度か言ってもらい、どの受け取り方がよく聞こえるかを比べる。tell(言ってもらう番か, 何回目, 全部で何回)。
  // 途中でやめたら null。その間の音は、あとで調べるために中継に残す(3日で消える)
  async compare(tell, { times = 5, quiet = 4000, each = 3000 } = {}) {
    if (!this.on || !this.wake || this.#calling) return null;
    const sleep = (ms) => new Promise((done) => setTimeout(done, ms));
    const test = this.#test = { results: {} }, modes = ["raw", "clean"];
    try {
      for (const [m, mode] of modes.entries()) {
        this.audio.stop();
        await this.#open(mode);
        this.wake.reset();
        this.#send({ t: "test", mode });
        tell(false, m * times, modes.length * times);
        await sleep(quiet);
        const result = test.results[mode] = { heard: 0, scores: [] };
        for (let i = 0; i < times && this.#test === test; i++) {
          test.best = 0; test.hit = false;
          tell(true, m * times + i + 1, modes.length * times);
          await sleep(each);
          result.heard += test.hit;
          result.scores.push(Math.round(test.best * 100) / 100);
        }
        this.#send({ t: "tested", mode, ...result, room: this.gain.room, loudest: this.gain.loudest, gain: this.gain.db, ...this.audio.settings });
        if (this.#test !== test) return null;
      }
    } finally {
      if (this.#test === test) this.#test = null;
      this.#send({ t: "tested" });
      this.audio.stop();
      this.on = false;
      const sum = ({ heard, scores } = { heard: 0, scores: [] }) => heard + scores.reduce((a, b) => a + b, 0) / (scores.length || 1);
      if (Object.keys(test.results).length === modes.length && !test.stopped) {
        this.mode = sum(test.results.raw) > sum(test.results.clean) ? "raw" : "clean";
        localStorage.setItem("mic-mode", this.mode);
      }
      await this.start();
    }
    return test.stopped ? null : test.results;
  }
  stopCompare() { if (this.#test) { this.#test.stopped = true; this.#test = null; } }

  stop() {
    this.hangup();
    this.audio.stop();
    this.on = false;
    this.#emit("change");
  }

  resume() { if (this.on) this.audio.resume(); }

  // 押して話し始める。このときは、登録した声かどうかを確かめない
  call(wake = null) {
    if (this.#calling || this.#test || !this.on) return;
    if (!this.server) return this.#ended({ why: "lost", error: "NAS につながっていません" });
    this.#calling = true;
    const before = wake ? this.#recent : [];
    this.#send({ t: "call", wake: !!wake, ...wake, mode: this.mode, before: before.reduce((n, b) => n + b.byteLength, 0), latency: this.audio.latency });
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
    this.#send({ t: "mic", mode: this.mode, label: this.microphone, room: this.gain.room, loudest: this.loudest, gain: this.gain.db, ...this.audio.settings });
    this.loudest = undefined;
  }

  #hear(raw, rate) {
    if (!this.#calling && !this.#enrolling) {     // 話している間は変えない
      const by = this.gain.learn(raw);
      if (by) {
        this.wake?.shift(by);
        // さかのぼって送る音も、これからの音と同じ大きさにそろえる
        this.#recent = this.#recent.map((b) => b.map((v) => Math.max(-32768, Math.min(32767, v * 10 ** (by / 20)))));
      }
    }
    this.#report(raw);
    if (this.metering) this.#emit("meter", decibels(raw));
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
    if (this.#test) {
      if (this.ws?.readyState === WebSocket.OPEN) this.ws.send(pcm);
      if (this.wake.feed(forWake, (score) => { this.#test.best = Math.max(this.#test.best ?? 0, score); })) this.#test.hit = true;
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
