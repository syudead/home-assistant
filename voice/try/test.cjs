// 使い方: node test.cjs <wake.js> <反応するはずの WAV>... --not <反応しないはずの WAV>...(16 kHz モノラル)
const fs = require('fs'), path = require('path');
const load = require(path.resolve(process.argv[2])), { Judge } = require('./detect.js');
load().then(wake => {
  let expected = true, failed = 0;
  for (const file of process.argv.slice(3)) {
    if (file === '--not') { expected = false; continue; }
    const bytes = fs.readFileSync(file), samples = new Float32Array((bytes.length - 44) / 2);
    samples.forEach((_, i) => samples[i] = bytes.readInt16LE(44 + i * 2) / 32768);
    let hit = false;
    const judge = new Judge(wake, () => {}, v => hit ||= v.hits[1]);
    judge.feed(samples);
    judge.finish();
    console.log(`${file}: ${hit ? '反応した' : '反応なし'}`);
    failed += hit !== expected;
  }
  process.exit(failed ? 1 : 0);
});
