// 音を検出器に通し、声の区切りごとに「反応したか」をまとめる。
const RATE = 16000;
const STEP = 480;                 // 検出器が1回に見る 30 ミリ秒
const LEVELS = [
  { name: '低', cutoff: 0.26 },
  { name: '標準', cutoff: 0.22 },
  { name: '高', cutoff: 0.13 },
];

class Judge {
  // onStep({score, speaking}) は 30 ミリ秒ごと、onVoice({at, seconds, peak, hits}) は声が1つ終わるごとに呼ぶ
  constructor(wake, onStep, onVoice) {
    Object.assign(this, { wake, onStep, onVoice });
    this.runners = LEVELS.map((_, i) => wake._wake_new(i));
    if (this.runners.includes(0)) throw new Error('検出器を始められません');
    this.memory = wake._malloc(STEP * 2);
    this.rest = new Float32Array(0);
    this.reset();
  }

  reset() {
    this.runners.forEach(r => this.wake._wake_reset(r));
    this.rest = new Float32Array(0);
    this.recent = [];
    this.floor = 0.004;           // 部屋の静かなときの大きさ
    this.time = 0;
    this.voice = null;
  }

  // 16 kHz モノラルの -1〜1 の音を、好きな長さで渡す
  feed(samples) {
    const all = new Float32Array(this.rest.length + samples.length);
    all.set(this.rest);
    all.set(samples, this.rest.length);
    let i = 0;
    for (; i + STEP <= all.length; i += STEP) this.step(all.subarray(i, i + STEP));
    this.rest = all.slice(i);
  }

  step(part) {
    let sum = 0;
    for (let i = 0; i < STEP; i++) {
      const v = Math.max(-1, Math.min(1, part[i]));
      sum += v * v;
      this.wake.HEAP16[(this.memory >> 1) + i] = v * 32767;
    }
    const loud = Math.sqrt(sum / STEP);
    const hits = this.runners.map(r => {
      const result = this.wake._wake_feed(r, this.memory, STEP);
      if (result < 0) throw new Error('検出器が止まりました');
      return result === 1;
    });
    this.recent = [...this.recent, this.wake._wake_score()].slice(-5);
    const score = this.recent.reduce((a, b) => a + b, 0) / 5;
    this.time += STEP / RATE;

    const speaking = loud > Math.max(0.006, this.floor * 3);
    if (!speaking) this.floor += (loud - this.floor) * 0.05;
    if (speaking && !this.voice) this.voice = { at: this.time, last: this.time, peak: 0, hits: [false, false, false] };
    if (!this.voice && hits.some(Boolean)) this.voice = { at: this.time, last: this.time, peak: 0, hits: [false, false, false] };
    const v = this.voice;
    if (v) {
      if (speaking) v.last = this.time;
      v.peak = Math.max(v.peak, score);
      v.hits = v.hits.map((h, i) => h || hits[i]);
      if (this.time - v.last > 0.7) {
        this.voice = null;
        const seconds = v.last - v.at;
        if (seconds > 0.2 || v.hits.some(Boolean)) this.onVoice({ at: v.at, seconds, peak: v.peak, hits: v.hits });
      }
    }
    this.onStep({ score, speaking });
  }

  // 録音の終わり。最後の声も区切る
  finish() { this.feed(new Float32Array(RATE)); }
}

if (typeof module !== 'undefined') module.exports = { Judge, LEVELS, RATE };
