// 同じ音を、少し遅くした音と速くした音でも検出器に聞かせると、気づく割合が上がるかを調べる。音は鳴らさない。
//   node wake_speeds.js wake.js 試験台の結果のフォルダ ...
//   node wake_speeds.js wake.js mic.wav noise.wav 雑音の調整(dB) 呼んだ時刻(秒)...     声を小さくしながら試す
// 高い声や早口は、遅くした音のほうで気づく。見るのは、どれかの速さのスコア(連続5つの平均)がしきい値を超えたか。
const fs = require("fs"), path = require("path");
const [,, lib, ...rest] = process.argv, RATE = 16000, STEP = 480, SPEEDS = [.8, .87, .94, 1, 1.08, 1.16];
const SETS = { "1.0": [1], "0.87+1": [.87, 1], "0.8+1": [.8, 1], "0.87+1+1.08": [.87, 1, 1.08], "0.8+0.87+0.94+1": [.8, .87, .94, 1], "全部": SPEEDS }, CUTS = [.08, .13, .22, .30];
const wav = (f) => { const b = fs.readFileSync(f), at = b.indexOf("data") + 8, ch = b.readUInt16LE(22), n = Math.floor((b.length - at) / 2 / ch), x = new Int16Array(b.buffer.slice(b.byteOffset + at, b.byteOffset + at + n * ch * 2));
  return Array.from({ length: ch }, (_, c) => Float64Array.from({ length: n }, (_, i) => x[i * ch + c])); };
(async () => {
  const wasm = await require(path.resolve(lib))(), d = wasm._wake_new(1), mem = wasm._malloc(STEP * 2);
  // 速さごとの [時刻, スコア]
  const scores = (x) => SPEEDS.map((r) => { wasm._wake_reset(d); const q = [0, 0, 0, 0, 0], out = [], n = Math.floor((x.length - 1) / r);
    for (let i = 0; i + STEP <= n; i += STEP) { for (let k = 0; k < STEP; k++) { const p = (i + k) * r, a = Math.floor(p); wasm.HEAP16[(mem >> 1) + k] = Math.max(-32768, Math.min(32767, Math.round(x[a] + (x[a + 1] - x[a]) * (p - a)))); }
      wasm._wake_feed(d, mem, STEP); q.shift(); q.push(wasm._wake_score()); out.push([(i + STEP) * r / RATE, q.reduce((a, v) => a + v) / 5]); } return out; });
  const table = (who, calls, wrong) => { console.log(`\n${who}  呼びかけ ${calls.length}回  しきい値 ${CUTS.join(" ")}  気づいた割合(%) | 誤反応`);
    for (const [name, set] of Object.entries(SETS)) { const ix = set.map((r) => SPEEDS.indexOf(r));
      console.log(name.padEnd(18), CUTS.map((T) => String(Math.round(100 * calls.filter((c) => ix.some((i) => c[i] > T)).length / calls.length)).padStart(4)).join(""), " |", CUTS.map((T) => String(wrong.filter((c) => ix.some((i) => c[i] > T)).length).padStart(3)).join("")); } };
  if (fs.statSync(rest[0]).isDirectory()) {
    const all = {};
    for (const dir of rest) for (const f of fs.readdirSync(dir).filter((f) => f.endsWith(".wav"))) {
      const [scene, mic] = f.split("."), plan = JSON.parse(fs.readFileSync(path.join(dir, scene + ".json"))), from = plan.offset[mic];
      wav(path.join(dir, f)).forEach((x, c) => { const s = scores(x), o = all[`${path.basename(dir)} ${mic} ${c}`] = all[`${path.basename(dir)} ${mic} ${c}`] || { calls: [], wrong: [] };
        for (const v of plan.calls) o.calls.push(s.map((a) => Math.max(0, ...a.filter(([t]) => t > v.at + from && t < v.end + from + 1).map((p) => p[1]))));
        // 呼んでいない間は、2秒ごとに区切って数える
        for (let t = 1; t < x.length / RATE; t += 2) if (!plan.calls.some((v) => t + 2 > v.at + from && t < v.end + from + 1)) o.wrong.push(s.map((a) => Math.max(0, ...a.filter(([u]) => u >= t && u < t + 2).map((p) => p[1]))));
      });
    }
    for (const [who, o] of Object.entries(all)) table(who, o.calls, o.wrong);
  } else {
    const [mic] = wav(rest[0]), [noise] = wav(rest[1]), loud = 10 ** (Number(rest[2]) / 20), at = rest.slice(3).map(Number);
    for (const db of [0, -4, -8, -12]) { const g = 10 ** (db / 20), h = Math.sqrt(1 - g * g) * loud, calls = [], wrong = [];
      for (let n = 0; n < (db ? 4 : 1); n++) { const s = scores(mic.map((v, i) => v * g + noise[(n * 53123 + i) % noise.length] * h));
        for (const t of at) calls.push(s.map((a) => Math.max(0, ...a.filter(([u]) => u > t - 1.2 && u < t + 1.2).map((p) => p[1]))));
        for (let t = 1; t < mic.length / RATE; t += 2) if (!at.some((v) => t + 2 > v - 1.2 && t < v + 1.5)) wrong.push(s.map((a) => Math.max(0, ...a.filter(([u]) => u >= t && u < t + 2).map((p) => p[1])))); }
      table(`録った声 ${db} dB`, calls, wrong); }
  }
})();
