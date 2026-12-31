// 端末で録った「Hey Muse」を、検出器の手前で少しずつ変えて聞かせ、どの変え方で気づきやすくなるかを比べる。
//   node wake_variants.js wake.js mic.wav noise.wav [呼んだ時刻(秒) ...]
// wake.js は Release の wakeword-web-1 にある。音はこの PC の外に出さない。
const fs = require("fs"), path = require("path");
const [,, lib, micFile, noiseFile, ...times] = process.argv;
const RATE = 16000, STEP = 480;
const read = (f) => { const b = fs.readFileSync(f); return Float64Array.from(new Int16Array(b.buffer.slice(b.byteOffset + 44, b.byteOffset + b.length - (b.length % 2)))); };

function biquad(x, [b0, b1, b2, a0, a1, a2]) {
  const y = new Float64Array(x.length); let x1 = 0, x2 = 0, y1 = 0, y2 = 0;
  for (let i = 0; i < x.length; i++) { const v = (b0 * x[i] + b1 * x1 + b2 * x2 - a1 * y1 - a2 * y2) / a0; x2 = x1; x1 = x[i]; y2 = y1; y1 = v; y[i] = v; }
  return y;
}
const parts = (f, q = 0.707) => { const w = 2 * Math.PI * f / RATE; return [Math.cos(w), Math.sin(w) / (2 * q)]; };
const highpass = (f) => (x) => { const [c, a] = parts(f); return biquad(x, [(1 + c) / 2, -(1 + c), (1 + c) / 2, 1 + a, -2 * c, 1 - a]); };
const lowpass = (f) => (x) => { const [c, a] = parts(f); return biquad(x, [(1 - c) / 2, 1 - c, (1 - c) / 2, 1 + a, -2 * c, 1 - a]); };
const highshelf = (f, db) => (x) => { const [c, a] = parts(f), A = 10 ** (db / 40), s = 2 * Math.sqrt(A) * a;
  return biquad(x, [A * (A + 1 + (A - 1) * c + s), -2 * A * (A - 1 + (A + 1) * c), A * (A + 1 + (A - 1) * c - s), A + 1 - (A - 1) * c + s, 2 * (A - 1 - (A + 1) * c), A + 1 - (A - 1) * c - s]); };
const peak = (f, db, q = 1) => (x) => { const [c, a] = parts(f, q), A = 10 ** (db / 40); return biquad(x, [1 + a * A, -2 * c, 1 - a * A, 1 + a / A, -2 * c, 1 - a / A]); };
const gain = (db) => (x) => x.map((v) => v * 10 ** (db / 20));
const speed = (r) => (x) => { const y = new Float64Array(Math.floor((x.length - 1) / r)); for (let i = 0; i < y.length; i++) { const p = i * r, k = Math.floor(p); y[i] = x[k] + (x[k + 1] - x[k]) * (p - k); } return y; };

(async () => {
  const wasm = await require(path.resolve(lib))(), d = wasm._wake_new(1), mem = wasm._malloc(STEP * 2);
  function scores(x) {
    wasm._wake_reset(d); const out = [], q = [0, 0, 0, 0, 0];
    for (let i = 0; i + STEP <= x.length; i += STEP) {
      for (let k = 0; k < STEP; k++) wasm.HEAP16[(mem >> 1) + k] = Math.max(-32768, Math.min(32767, Math.round(x[i + k])));
      wasm._wake_feed(d, mem, STEP); q.shift(); q.push(wasm._wake_score()); out.push(q.reduce((a, b) => a + b) / 5);
    }
    return out;
  }
  const mic = read(micFile), noise = read(noiseFile);
  // 呼んだ時刻が無ければ、元の録音のスコアの山から探す
  let at = times.map(Number);
  if (!at.length) { const s = scores(mic); for (let i = 0; i < s.length; i++) if (s[i] > 0.05 && s[i] === Math.max(...s.slice(Math.max(0, i - 50), i + 50))) at.push(i * STEP / RATE); }
  // 声だけを g 下げる代わりに、全体を下げて、減った分の雑音を足す
  const far = (db) => (x) => { const g = 10 ** (db / 20), h = Math.sqrt(1 - g * g); return x.map((v, i) => v * g + noise[i % noise.length] * h); };
  const front = {
    "そのまま": (x) => x, "感度+6dB": gain(6), "感度+12dB": gain(12), "感度-12dB": gain(-12),
    "低音切り150": highpass(150), "低音切り250": highpass(250), "低音切り400": highpass(400),
    "高音切り4k": lowpass(4000), "高音切り6k": lowpass(6000),
    "2k以上+4": highshelf(2000, 4), "2k以上+8": highshelf(2000, 8), "2k以上-4": highshelf(2000, -4), "2k以上-8": highshelf(2000, -8),
    "4k以上+8": highshelf(4000, 8), "4k以上-8": highshelf(4000, -8),
    "500+6": peak(500, 6), "500-6": peak(500, -6), "1k+6": peak(1000, 6), "1k-6": peak(1000, -6),
    "2k+6": peak(2000, 6), "2k-6": peak(2000, -6), "3k+6": peak(3000, 6), "3k-6": peak(3000, -6),
    "速さ0.85": speed(.85), "速さ0.9": speed(.9), "速さ0.95": speed(.95), "速さ1.05": speed(1.05), "速さ1.1": speed(1.1), "速さ1.15": speed(1.15), "速さ1.2": speed(1.2),
  };
  const slow = (name) => name.startsWith("速さ") ? Number(name.slice(2)) : 1;
  console.log("呼んだ時刻:", at.map((t) => t.toFixed(1)).join(" "));
  for (const db of [0, -4, -8, -12]) {
    console.log(`\n== 声を ${db} dB (雑音はそのまま) | 呼びかけごとの最高 | 0.22 / 0.13 を超えた数 | 呼びかけ以外の最高`);
    const base = db ? far(db)(mic) : mic;
    for (const [name, f] of Object.entries(front)) {
      const s = scores(f(base)), r = slow(name), near = (i, t) => { const u = i * STEP / RATE * r; return u > t - 1.2 && u < t + 1; };
      const best = at.map((t) => Math.max(0, ...s.filter((_, i) => near(i, t))));
      const other = Math.max(...s.filter((_, i) => i * STEP / RATE * r > 1 && !at.some((t) => near(i, t))));
      console.log(name.padEnd(12), best.map((v) => v.toFixed(2)).join(" "), "|", best.filter((v) => v > .22).length, "/", best.filter((v) => v > .13).length, "|", other.toFixed(2));
    }
  }
})();
