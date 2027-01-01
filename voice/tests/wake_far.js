// 端末で録った「Hey Muse」を、雑音はそのままで声だけ小さくし、しきい値と「直前の20秒(小さいほうから PART、端末と同じなら95%)より何 dB 大きいか」の条件ごとに、気づく割合を比べる。
//   node wake_far.js wake.js mic.wav noise.wav 雑音の調整(dB) 呼んだ時刻(秒)...
const fs = require("fs"), path = require("path");
const [,, lib, micFile, noiseFile, trim, ...times] = process.argv;
const PART = Number(process.env.PART || .95), RATE = 16000, STEP = 480, CHUNK = 320, at = times.map(Number);
const read = (f) => { const b = fs.readFileSync(f); return Float64Array.from(new Int16Array(b.buffer.slice(b.byteOffset + 44, b.byteOffset + b.length - (b.length % 2)))); };
const speed = (r, x) => { const y = new Float64Array(Math.floor((x.length - 1) / r)); for (let i = 0; i < y.length; i++) { const p = i * r, k = Math.floor(p); y[i] = x[k] + (x[k + 1] - x[k]) * (p - k); } return y; };
(async () => {
  const wasm = await require(path.resolve(lib))(), d = wasm._wake_new(1), mem = wasm._malloc(STEP * 2);
  const scores = (x) => { wasm._wake_reset(d); const out = [], q = [0, 0, 0, 0, 0];
    for (let i = 0; i + STEP <= x.length; i += STEP) { for (let k = 0; k < STEP; k++) wasm.HEAP16[(mem >> 1) + k] = Math.max(-32768, Math.min(32767, Math.round(x[i + k])));
      wasm._wake_feed(d, mem, STEP); q.shift(); q.push(wasm._wake_score()); out.push(q.reduce((a, b) => a + b) / 5); } return out; };
  const mic = read(micFile), noise = read(noiseFile).map((v) => v * 10 ** (trim / 20));
  // 録音の頭が呼びかけに近いので、前に21秒の雑音を足す
  const lead = 21 * RATE, Ts = [.13, .10, .08], gates = [5, 6, 7, 8], tries = 8;
  for (const db of [0, -4, -6, -8, -10, -12]) {
    const hit = {}, hit2 = {}, each = at.map(() => 0); let other = 0;
    for (let n = 0; n < (db ? tries : 4); n++) {
      const g = 10 ** (db / 20), h = Math.sqrt(1 - g * g), off = n * 53123;
      const x = new Float64Array(lead + mic.length);
      for (let i = 0; i < x.length; i++) x[i] = i < lead ? noise[(off + i) % noise.length] : mic[i - lead] * g + noise[(off + i) % noise.length] * h;
      const s = scores(x), s2 = scores(speed(.9, x)), E = [];
      for (let i = 0; i + CHUNK <= x.length; i += CHUNK) { let e = 0; for (let k = 0; k < CHUNK; k++) e += x[i + k] ** 2; E.push(10 * Math.log10(e / CHUNK / 32768 ** 2 + 1e-12)); }
      const rise = (t) => { const c = Math.floor(t * 50); let top = -200; for (let i = Math.max(0, c - 50); i + 5 <= c + 1; i++) top = Math.max(top, E.slice(i, i + 5).reduce((a, b) => a + b) / 5);
const p = []; for (let i = Math.max(0, c - 1000); i + 5 <= c - 50; i += 5) p.push(E.slice(i, i + 5).reduce((a, b) => a + b) / 5);
        p.sort((a, b) => a - b); return top - p[Math.floor(p.length * PART)]; };
      for (const T of Ts) for (const G of gates) at.forEach((t, k) => {
        const ok = (s, r) => s.some((v, i) => { const u = (i + 1) * STEP / RATE * r; return u > t + 21 - 1.2 && u < t + 21 + 1.2 && v > T && (v > .30 || rise(u) >= G); });
        const a = ok(s, 1), b = a || ok(s2, .9);
        hit[T + "/" + G] = (hit[T + "/" + G] || 0) + a; hit2[T + "/" + G] = (hit2[T + "/" + G] || 0) + b;
        if (a && T === .08 && G === 6) each[k]++;
      });
      s.forEach((v, i) => { const u = (i + 1) * STEP / RATE - 21; if (!at.some((t) => u > t - 1.2 && u < t + 1.5)) other = Math.max(other, v); });
    }
    const all = at.length * (db ? tries : 4), pc = (v) => String(Math.round(100 * v / all)).padStart(4);
    console.log(`\n声 ${db} dB  呼びかけ以外の最高 ${other.toFixed(3)}  0.08/6dB で気づいた回数(呼びかけごと) ${each.join(" ")} (各${all / at.length})`);
    console.log("しきい値 | 5dB 6dB 7dB 8dB | 速さ0.9の検出器も足すと");
    for (const T of Ts) console.log(String(T).padEnd(6), gates.map((G) => pc(hit[T + "/" + G])).join(""), " |", gates.map((G) => pc(hit2[T + "/" + G])).join(""));
  }
})();
