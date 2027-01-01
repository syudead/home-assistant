// 「Hey Muse」の検出。音はこの端末の外に出さない。
// 検出器 wake.js は voice/try/build.sh で作り、Release の wakeword-web-1 に置いたもの。

const RATE = 16000;
const STEP = 480;

// 離れた「Hey Muse」は、スコアが急に下がる。静かな部屋では低いスコアでも反応し、テレビなどが鳴っている部屋では高いスコアを求める。
// 考え方と数字は voice/watcher/quiet_wake.h と同じ。時間は、検出器が1回に見る 30 ミリ秒を単位にする。
const LOW = 0.08, SURE = 0.30;
const RISE_DB = 6;
const CALL = 33, TENTH = 3;           // 呼びかけの1秒と、大きさをならす0.1秒
const ROOM = 210, ROOM_LEAST = 33;    // その前の19秒。聞き始めは3秒分あれば比べる
const PAUSE = 67;                     // 一度気づいたら2秒は待つ
const NEARLY = 0.04;                  // 反応しなかったが、惜しかった

const mean = (x) => x.reduce((s, v) => s + v, 0) / x.length;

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
    self.runner = self.wasm._wake_new(1);
    if (!self.runner) throw new Error("検出器を始められません");
    self.memory = self.wasm._malloc(STEP * 2);
    self.room = [];
    self.reset();
    await self.check();
    return self;
  }

  // iPadOS の更新などで検出が壊れていたら、使い始める前に分かるように、録音した「Hey Muse」で確かめる。音は鳴らさない
  async check() {
    const bytes = await (await fetch("hey-muse.wav")).arrayBuffer();
    const sound = Float32Array.from(new Int16Array(bytes, 44), (v) => v / 32768);
    let best = 0;
    this.feed(sound, (score) => { best = Math.max(best, score); });
    if (best < SURE) throw new Error("「Hey Muse」の検出が動きません");
    this.room = [];
    this.reset();
  }

  // 16 kHz の音を渡す。呼びかけに気づいたら、そのときの数字 {score, rise, room} を返す。room は部屋の音(dBFS)で、まだ分からなければ null
  feed(x, onScore) {
    const all = new Float32Array(this.rest.length + x.length);
    all.set(this.rest); all.set(x, this.rest.length);
    let hit = null, i = 0;
    for (; i + STEP <= all.length; i += STEP) {
      const heap = this.wasm.HEAP16, at = this.memory >> 1;
      let power = 0;
      for (let k = 0; k < STEP; k++) {
        const v = Math.max(-1, Math.min(1, all[i + k]));
        power += v * v;
        heap[at + k] = Math.round(v * 32767);
      }
      if (this.wasm._wake_feed(this.runner, this.memory, STEP) < 0) throw new Error("検出器が止まりました");
      this.#level(10 * Math.log10(power / STEP + 1e-10));
      this.scores = [...this.scores.slice(-4), this.wasm._wake_score()];
      const score = mean(this.scores);
      onScore?.(score);
      hit ??= this.#judge(score);
    }
    this.rest = all.slice(i);
    return hit;
  }

  // 渡す音の大きさを変えた。覚えている大きさも合わせる
  shift(db) {
    for (const list of [this.levels, this.leaving, this.room]) list.forEach((v, i) => { list[i] = v + db; });
  }

  #level(db) {
    this.levels.push(db);
    if (this.levels.length <= CALL) return;
    this.leaving.push(this.levels.shift());
    if (this.leaving.length < TENTH) return;
    this.room.push(mean(this.leaving));
    this.leaving = [];
    if (this.room.length > ROOM) this.room.shift();
  }

  // この1秒でいちばん大きい0.1秒が、その前の部屋の音(小さいほうから95%のところ)より何 dB 大きいか
  #compare(score) {
    if (this.room.length < ROOM_LEAST || this.levels.length < CALL) return { score, rise: 0, room: null };
    const room = [...this.room].sort((a, b) => a - b)[Math.floor(this.room.length * 0.95)];
    let loud = -200;
    for (let i = 0; i + TENTH <= CALL; i++) loud = Math.max(loud, mean(this.levels.slice(i, i + TENTH)));
    return { score, rise: loud - room, room };
  }

  #judge(score) {
    if (this.pause) { this.pause--; return null; }
    if (this.scores.length < 5 || score <= NEARLY) return this.#missed();
    const now = this.#compare(score);
    if (score > SURE || (score > LOW && now.rise >= RISE_DB)) {
      this.nearly = null;
      this.pause = PAUSE;
      return now;
    }
    if (!this.nearly || score > this.nearly.score) this.nearly = now;
    return null;
  }

  // 惜しかった声が終わったら、数字だけを知らせる。届かない理由を、あとで調べるために使う
  #missed() {
    if (this.nearly) this.onMissed?.(this.nearly);
    this.nearly = null;
    return null;
  }

  // 通話などで聞いていなかった。部屋の音は覚えておく
  reset() {
    this.wasm._wake_reset(this.runner);
    this.rest = new Float32Array(0);
    this.scores = []; this.levels = []; this.leaving = [];
    this.pause = 0; this.nearly = null;
  }
}

export { RATE as WAKE_RATE };
