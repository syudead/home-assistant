// respeaker_play.py の録音で、左(生のマイク1つ)と右(4つのマイクの処理のあと)が「Hey Muse」に気づいた割合を比べる。
//   node respeaker_score.js wake.js 結果のフォルダ ...
// 生のマイクは音が小さいので、声がいちばん大きい条件の中央値を -34 dBFS にそろえてから検出器に渡す。
const fs = require("fs"), path = require("path");
const [,, lib, ...dirs] = process.argv, RATE = 16000, STEP = 480;
(async () => {
  const wasm = await require(path.resolve(lib))(), d = wasm._wake_new(1), mem = wasm._malloc(STEP * 2);
  for (const dir of dirs) {
    const b = fs.readFileSync(path.join(dir, "rs.wav")), at = b.indexOf("data") + 8, n = Math.floor((b.length - at) / 4);
    const all = new Int16Array(b.buffer.slice(b.byteOffset + at, b.byteOffset + at + n * 4)), { calls, room } = JSON.parse(fs.readFileSync(path.join(dir, "calls.json")));
    console.log(`\n${dir}  部屋の音(生のマイク) ${room.toFixed(0)} dB`);
    for (const c of [0, 1]) {
      const x = Float64Array.from({ length: n }, (_, i) => all[i * 2 + c]), E = [];
      for (let i = 0; i + 320 <= n; i += 320) { let s = 0; for (let k = 0; k < 320; k++) s += x[i + k] ** 2; E.push(10 * Math.log10(s / 320 / 32768 ** 2 + 1e-12)); }
      const mean5 = (i) => (E[i] + E[i + 1] + E[i + 2] + E[i + 3] + E[i + 4]) / 5, end = (i) => i + 1 < calls.length ? calls[i + 1].at : n / RATE;
      const loud = (i) => { let m = -200; for (let j = Math.floor(calls[i].at * 50); j + 5 <= Math.min(E.length, (calls[i].at + 2.4) * 50); j++) m = Math.max(m, mean5(j)); return m; };
      const overs = [...new Set(calls.map((v) => v.over))], first = calls.map((_, i) => i).filter((i) => calls[i].over === overs[0]).map(loud).sort((a, v) => a - v);
      const up = -34 - first[first.length >> 1], g = 10 ** (up / 20), q = [0, 0, 0, 0, 0], hits = calls.map(() => [0, 0, 0]); let wrong = 0, wait = 0;
      wasm._wake_reset(d);
      for (let i = 0; i + STEP <= n; i += STEP) {
        for (let k = 0; k < STEP; k++) wasm.HEAP16[(mem >> 1) + k] = Math.max(-32768, Math.min(32767, Math.round(x[i + k] * g)));
        wasm._wake_feed(d, mem, STEP); q.shift(); q.push(wasm._wake_score());
        const s = q.reduce((a, v) => a + v) / 5, t = (i + STEP) / RATE; if (s <= .08) continue;
        const j = Math.floor(t * 50); let rise = 0;
        if (j >= 200) { let top = -200; for (let m = j - 50; m + 5 <= j; m++) top = Math.max(top, mean5(m)); rise = top - E.slice(j - 200, j - 50).sort((a, v) => a - v)[120]; }
        const ok = [s > .22, s > .22 || rise >= 6], w = calls.findIndex((v, i) => t > v.at && t < Math.min(end(i), v.at + 3.2));
        if (w < 0) { if (ok[1] && t > wait) wrong++, wait = t + 2; continue; }
        hits[w][0] |= ok[0]; hits[w][1] |= ok[1]; hits[w][2] = Math.max(hits[w][2], s);
      }
      console.log(c ? "4つのマイクの処理のあと" : "生のマイク1つ", `(${up.toFixed(0)} dB 足した)`, " 呼んでいないときの反応", wrong);
      for (const o of overs) { const h = hits.filter((_, i) => calls[i].over === o), pc = (k) => `${h.filter((v) => v[k]).length}/${h.length}`;
        console.log(`  部屋より ${String(o).padStart(2)} dB 大きい声: SDKのまま ${pc(0)}、Watcherの条件 ${pc(1)}   スコア ${h.map((v) => v[2].toFixed(2)).join(" ")}`); }
    }
  }
})();
