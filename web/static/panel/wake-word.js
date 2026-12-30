// 「Hey Muse」の検出。音はこの端末の外に出さない。
// 検出器 wake.js は voice/try/build.sh で作り、Release の wakeword-web-1 に置いたもの。

const RATE = 16000;
const STEP = 480;
const SENSITIVITY = 1; // 0 低、1 標準、2 高

function loadScript() {
  if (window.loadWake) return Promise.resolve();
  return new Promise((resolve, reject) => {
    const script = document.createElement("script");
    script.src = "wake.js";
    script.onload = resolve;
    script.onerror = () => reject(new Error("検出器を読み込めません"));
    document.head.append(script);
  });
}

export class WakeWord {
  static async load() {
    await loadScript();
    const self = new WakeWord();
    self.wasm = await window.loadWake();
    self.runner = self.wasm._wake_new(SENSITIVITY);
    if (!self.runner) throw new Error("検出器を始められません");
    self.memory = self.wasm._malloc(STEP * 2);
    self.rest = new Float32Array(0);
    await self.check();
    return self;
  }

  // iPadOS の更新などで検出が壊れていたら、使い始める前に分かるように、録音した「Hey Muse」で確かめる。音は鳴らさない
  async check() {
    const bytes = await (await fetch("hey-muse.wav")).arrayBuffer();
    const sound = Float32Array.from(new Int16Array(bytes, 44), (v) => v / 32768);
    if (!this.feed(sound)) throw new Error("「Hey Muse」の検出が動きません");
    this.reset();
  }

  // 16 kHz の音を渡す。呼びかけに気づいたら true
  feed(x) {
    const all = new Float32Array(this.rest.length + x.length);
    all.set(this.rest); all.set(x, this.rest.length);
    let hit = false, i = 0;
    for (; i + STEP <= all.length; i += STEP) {
      const heap = this.wasm.HEAP16, at = this.memory >> 1;
      for (let k = 0; k < STEP; k++) heap[at + k] = Math.max(-1, Math.min(1, all[i + k])) * 32767;
      const result = this.wasm._wake_feed(this.runner, this.memory, STEP);
      if (result < 0) throw new Error("検出器が止まりました");
      hit ||= result === 1;
    }
    this.rest = all.slice(i);
    return hit;
  }

  reset() { this.wasm._wake_reset(this.runner); this.rest = new Float32Array(0); }
}

export { RATE as WAKE_RATE };
