// bench_scene.py の録音ごとに、反応の決まりを並べて、気づいた回数と誤反応を数える。音は鳴らさないので、何度でも試せる。
//   node bench_score.js wake.js 結果のフォルダ [足す大きさ(dB)]
// 最後に、呼びかけが直前の1秒より何 dB 大きく届いたか(1つめのマイクで測る)で分けて、全部の場面をまとめる。
const fs = require("fs"), path = require("path");
const [,, lib, dir, gain = "0"] = process.argv, RATE = 16000, STEP = 480;
// [確か, 最低, 差 dB]: スコアが「確か」を超えるか、「最低」を超えて、直前の3秒より「差」以上大きい
const RULES = { "SDKのまま": [.22, 9, 0], "版14・19": [.22, .08, 6], "0.13だけ": [.13, 9, 0], "0.08だけ": [.08, 9, 0], "0.05だけ": [.05, 9, 0] };
const sums = {}, heard = {};
(async () => {
  const wasm = await require(path.resolve(lib))(), d = wasm._wake_new(1), mem = wasm._malloc(STEP * 2), g = 10 ** (Number(gain) / 20);
  for (const f of fs.readdirSync(dir).filter((f) => f.endsWith(".wav")).sort()) {
    const [scene, mic] = f.split("."), plan = JSON.parse(fs.readFileSync(path.join(dir, scene + ".json"))), b = fs.readFileSync(path.join(dir, f));
    const ch = b.readUInt16LE(22), at = b.indexOf("data") + 8, n = Math.floor((b.length - at) / 2 / ch), all = new Int16Array(b.buffer.slice(b.byteOffset + at, b.byteOffset + at + n * ch * 2));
    for (let c = 0; c < ch; c++) {
      const x = Int16Array.from({ length: n }, (_, i) => Math.max(-32768, Math.min(32767, all[i * ch + c] * g))), E = [], q = [0, 0, 0, 0, 0], from = plan.offset[mic];
      for (let i = 0; i + 320 <= n; i += 320) { let s = 0; for (let k = 0; k < 320; k++) s += x[i + k] ** 2; E.push(10 * Math.log10(s / 320 / 32768 ** 2 + 1e-12)); }
      const mean5 = (i) => (E[i] + E[i + 1] + E[i + 2] + E[i + 3] + E[i + 4]) / 5;
      const got = Object.fromEntries(Object.keys(RULES).map((r) => [r, { hit: new Set(), wrong: 0, wait: 0 }])), best = plan.calls.map(() => 0);
      wasm._wake_reset(d);
      for (let i = 0; i + STEP <= n; i += STEP) {
        wasm.HEAP16.set(x.subarray(i, i + STEP), mem >> 1); wasm._wake_feed(d, mem, STEP); q.shift(); q.push(wasm._wake_score());
        const s = q.reduce((a, v) => a + v) / 5, t = (i + STEP) / RATE - from, j = Math.floor((i + STEP) / 320), w = plan.calls.findIndex((v) => t > v.at && t < v.end + 1);
        if (w >= 0) best[w] = Math.max(best[w], s);
        if (s <= .05) continue;
        let rise = 0;
        if (j >= 200) { let top = -200; for (let m = j - 50; m + 5 <= j; m++) top = Math.max(top, mean5(m)); rise = top - E.slice(j - 200, j - 50).sort((a, v) => a - v)[120]; }
        for (const [r, [sure, least, dB]] of Object.entries(RULES)) if (s > sure || (s > least && rise >= dB)) { const o = got[r]; if (w >= 0) o.hit.add(w); else if (t > o.wait) o.wrong++; if (t > o.wait) o.wait = t + 2; }
      }
      plan.calls.forEach((v, k) => {
        const a = Math.floor((v.at + from) * 50), z = Math.min(E.length - 5, Math.floor((v.end + from) * 50)); let top = -200; for (let m = a; m < z; m++) top = Math.max(top, mean5(m));
        const before = E.slice(Math.max(0, a - 50), a).reduce((p, v) => p + 10 ** (v / 10), 0) / 50, key = `${scene} ${k}`;
        heard[key] = heard[key] ?? top - 10 * Math.log10(before);
        const band = heard[key] < 6 ? "6dB未満" : heard[key] < 12 ? "6〜12dB" : "12dB以上", who = mic + (ch > 1 ? (c ? " 右" : " 左") : "");
        const o = ((sums[band] = sums[band] || {})[who] = sums[band][who] || { n: 0, sdk: 0, ours: 0 }); o.n++; o.sdk += got["SDKのまま"].hit.has(k); o.ours += got["版14・19"].hit.has(k);
      });
      const e = [...E].sort((a, v) => a - v), name = mic + (ch > 1 ? (c ? " 右" : " 左") : "");
      console.log(`${scene.padEnd(7)} ${name.padEnd(13)} 音 ${e[E.length * .1 | 0].toFixed(0)}〜${e[E.length * .97 | 0].toFixed(0)} dB  ` + Object.entries(got).map(([r, o]) => `${r} ${o.hit.size}/${plan.calls.length} 誤${o.wrong}`).join("  ") + "  スコア " + best.map((v) => v.toFixed(2)).join(" "));
    }
  }
  for (const band of ["12dB以上", "6〜12dB", "6dB未満"]) if (sums[band]) console.log(`まとめ ${band}  ` + Object.entries(sums[band]).map(([w, o]) => `${w}: SDKのまま ${o.sdk}/${o.n}、版14・19 ${o.ours}/${o.n}`).join("  "));
})();
