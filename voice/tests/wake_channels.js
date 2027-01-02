// 録った音のチャンネルごとに、「Hey Muse」に気づいた時刻と回数を数える。
//   node wake_channels.js wake.js 録音.wav [区切りの秒 ...]
// 区切りを渡すと、その間ごと(2m、3m など)に数える。「惜しい」は、スコアが 0.04 を超えたが反応しなかった所。
const fs = require("fs"), path = require("path");
const [,, lib, file, ...cuts] = process.argv, RATE = 16000, STEP = 480;
(async () => {
  const b = fs.readFileSync(file), ch = b.readUInt16LE(22), rate = b.readUInt32LE(24), at = b.indexOf("data") + 8;
  if (rate !== RATE) throw new Error(`${rate} Hz の録音は読めない`);
  const all = new Int16Array(b.buffer.slice(b.byteOffset + at, b.byteOffset + at + Math.floor((b.length - at) / 2 / ch) * 2 * ch));
  const wasm = await require(path.resolve(lib))(), d = wasm._wake_new(1), mem = wasm._malloc(STEP * 2), n = all.length / ch;
  const edges = [0, ...cuts.map(Number), n / RATE];
  for (let c = 0; c < ch; c++) {
    const x = Int16Array.from({ length: n }, (_, i) => all[i * ch + c]), E = [], q = [0, 0, 0, 0, 0], found = { "SDKのまま": [], "Watcherの条件": [] }, near = [];
    for (let i = 0; i + 320 <= n; i += 320) { let s = 0; for (let k = 0; k < 320; k++) s += x[i + k] ** 2; E.push(10 * Math.log10(s / 320 / 32768 ** 2 + 1e-12)); }
    const mean5 = (i) => (E[i] + E[i + 1] + E[i + 2] + E[i + 3] + E[i + 4]) / 5;
    wasm._wake_reset(d);
    const wait = { "SDKのまま": 0, "Watcherの条件": 0 };
    for (let i = 0; i + STEP <= n; i += STEP) {
      wasm.HEAP16.set(x.subarray(i, i + STEP), mem >> 1); wasm._wake_feed(d, mem, STEP); q.shift(); q.push(wasm._wake_score());
      const s = q.reduce((a, v) => a + v) / 5, t = (i + STEP) / RATE, k = Math.floor((i + STEP) / 320);
      let rise = 0;
      if (s > .08 && k >= 200) { let top = -200; for (let j = k - 50; j + 5 <= k; j++) top = Math.max(top, mean5(j)); rise = top - E.slice(k - 200, k - 50).sort((a, v) => a - v)[120]; }
      const hit = { "SDKのまま": s > .22, "Watcherの条件": s > .22 || rise >= 6 };
      for (const r in hit) if (hit[r] && t >= wait[r]) { found[r].push(t); wait[r] = t + 2; }
      if (s > .04) { const l = near[near.length - 1]; if (l && t - l[0] < 1.5) l[1] = Math.max(l[1], s); else near.push([t, s]); }
    }
    const sorted = [...E].sort((a, v) => a - v);
    console.log(`\nチャンネル ${c}  音の大きさ 静かな所 ${sorted[E.length * .1 | 0].toFixed(0)} dB、大きい所 ${sorted[E.length * .95 | 0].toFixed(0)} dB`);
    for (const r in found) console.log(r.padEnd(12), edges.slice(1).map((e, i) => `${edges[i].toFixed(0)}〜${e.toFixed(0)}秒: ${found[r].filter((t) => t >= edges[i] && t < e).length}回`).join("  "), " 時刻", found[r].map((t) => t.toFixed(1)).join(" "));
    console.log("惜しい      ", near.filter(([t]) => !found["Watcherの条件"].some((u) => Math.abs(u - t) < 2)).map(([t, s]) => `${t.toFixed(1)}(${s.toFixed(2)})`).join(" "));
  }
})();
