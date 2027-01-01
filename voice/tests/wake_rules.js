// 端末で録った「Hey Muse」で、反応の決まりごとに気づく割合を比べる。雑音はそのままで、声だけ小さくする。
//   node wake_rules.js wake.js mic.wav noise.wav 雑音の調整(dB) 呼んだ時刻(秒)...
// 決まり: スコアが「確か」を超えるか、「最低」を超えて、直前の「窓」秒(小さいほうから割合 P)より「差」dB 以上大きい。
// 場面: 1回だけ呼ぶ / 5秒おきに3回呼ぶ(2回目と3回目) / 呼ぶ1.5秒前まで同じ大きさの声が4秒続く
const fs = require("fs"), path = require("path");
const [,, lib, micFile, noiseFile, trim, ...times] = process.argv;
const RATE = 16000, STEP = 480, CHUNK = 320, at = times.map(Number);
const RULES = { "SDKのまま 0.22": [.22, 9, 3, .8, 6], "版14": [.22, .08, 3, .8, 6], "版18": [.30, .08, 19, .95, 6], "0.18だけ": [.18, 9, 3, .8, 6], "0.15だけ": [.15, 9, 3, .8, 6],
  "0.20+0.08/2秒/95%/6dB": [.20, .08, 2, .95, 6], "0.18+0.08/2秒/95%/6dB": [.18, .08, 2, .95, 6], "0.18+0.08/2秒/95%/8dB": [.18, .08, 2, .95, 8],
  "0.18+0.10/2秒/80%/8dB": [.18, .10, 2, .8, 8], "0.18+0.10/3秒/80%/10dB": [.18, .10, 3, .8, 10], "0.18+0.08/5秒/80%/10dB": [.18, .08, 5, .8, 10] };
const read = (f) => { const b = fs.readFileSync(f); return Float64Array.from(new Int16Array(b.buffer.slice(b.byteOffset + 44, b.byteOffset + b.length - (b.length % 2)))); };
const mean5 = (a, i) => (a[i] + a[i + 1] + a[i + 2] + a[i + 3] + a[i + 4]) / 5;
(async () => {
  const wasm = await require(path.resolve(lib))(), d = wasm._wake_new(1), mem = wasm._malloc(STEP * 2);
  const scores = (x) => { wasm._wake_reset(d); const out = [], q = [0, 0, 0, 0, 0];
    for (let i = 0; i + STEP <= x.length; i += STEP) { for (let k = 0; k < STEP; k++) wasm.HEAP16[(mem >> 1) + k] = Math.max(-32768, Math.min(32767, Math.round(x[i + k])));
      wasm._wake_feed(d, mem, STEP); q.shift(); q.push(wasm._wake_score()); out.push(q.reduce((a, b) => a + b) / 5); } return out; };
  const mic = read(micFile), noise = read(noiseFile).map((v) => v * 10 ** (trim / 20)), cut = (a, b) => mic.slice(Math.max(0, a * RATE | 0), b * RATE | 0);
  const call = (t) => cut(t - 1, t + .8);      // 呼びかけだけ
  const FIRST = 21;
  const scenes = {
    "1回だけ": (t) => [[call(t), FIRST]],
    "5秒おきの2、3回目": (t) => [[call(t), FIRST - 10, 1], [call(t), FIRST - 5], [call(t), FIRST]],
    "直前まで声が続く": (t) => { const c = cut(t - .8, t); return [0, 1, 2, 3, 4].map((i) => [c.map((v, k) => v * ((k % 4000) < 3000 ? 1 : .3)).reverse(), FIRST - 1.5 - 1 - 4 + i * .8, 1]).concat([[call(t), FIRST]]); } };
  for (const [name, make] of Object.entries(scenes)) {
    console.log("\n" + name + "  気づいた割合(%)  声の大きさ " + [0, -4, -6, -8, -10].map((v) => String(v).padStart(4)).join(""));
    const hit = {}; let n = {};
    for (const db of [0, -4, -6, -8, -10]) for (const t of at) for (let k = 0; k < 4; k++) {
      const g = 10 ** (db / 20), h = Math.sqrt(1 - g * g), off = k * 53123 + Math.round(t * 7919), x = new Float64Array((FIRST + 3) * RATE), v = new Float64Array(x.length), has = new Uint8Array(x.length), ends = [];
      for (const [s, from, skip] of make(t)) { const a = Math.round(from * RATE); s.forEach((w, i) => { v[a + i] = w * g; has[a + i] = 1; }); if (!skip) ends.push(from + 1); }
      for (let i = 0; i < x.length; i++) x[i] = v[i] + noise[(off + i) % noise.length] * (has[i] ? h : 1);
      const s = scores(x), E = []; for (let i = 0; i + CHUNK <= x.length; i += CHUNK) { let e = 0; for (let j = 0; j < CHUNK; j++) e += x[i + j] ** 2; E.push(10 * Math.log10(e / CHUNK / 32768 ** 2 + 1e-12)); }
      const rise = (u, W, P) => { const c = Math.floor(u * 50), p = []; let top = -200; for (let i = c - 50; i + 5 <= c + 1; i++) top = Math.max(top, mean5(E, i));
        for (let i = c - 50 - W * 50; i + 5 <= c - 50; i += 5) if (i >= 0) p.push(mean5(E, i)); p.sort((a, b) => a - b); return top - p[Math.floor(p.length * P)]; };
      n[db] = (n[db] || 0) + ends.length;
      for (const [r, [sure, least, W, P, G]] of Object.entries(RULES)) { hit[r] = hit[r] || {};
        for (const e of ends) hit[r][db] = (hit[r][db] || 0) + s.some((m, i) => { const u = (i + 1) * STEP / RATE; return u > e - 1.2 && u < e + 1.2 && (m > sure || (m > least && rise(u, W, P) >= G)); }); }
    }
    for (const r of Object.keys(RULES)) console.log(r.padEnd(26), [0, -4, -6, -8, -10].map((v) => String(Math.round(100 * hit[r][v] / n[v])).padStart(4)).join(""));
  }
})();
