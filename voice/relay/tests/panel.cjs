// iPad の画面を、模擬の家電、中継、模擬の Muse とつなぎ、録音の声をマイクに入れて通しで試す。家電も音も出ない。
// 使い方: node panel.cjs <paneltest> <serve.py を動かす python> <声のモデル> <作業フォルダ> <試験の名前>...
// 作業フォルダには、mics.py で作った WAV(mic-*.wav)を置いておく。
const { chromium } = require("playwright");
const { spawn } = require("child_process");
const fs = require("fs"), path = require("path"), assert = require("assert");
const [panel, python, model, work, ...names] = process.argv.slice(2);
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function until(what, f, seconds = 20) {
  for (const end = Date.now() + seconds * 1000; Date.now() < end; await sleep(100)) {
    const v = await f().catch(() => null);
    if (v) return v;
  }
  throw new Error(`来ない: ${what}`);
}

async function talked(t) {
  await until("聞いた文", () => t.page.locator("#heard", { hasText: "暖房を23度にして" }).isVisible());
  assert.equal(await t.page.textContent("#said"), "暖房を23度にしました");
  await t.shot("talk");
  await until("帯が消える", () => t.page.locator("#talk").isHidden());
  await sleep(500);
  const calls = t.calls();
  assert.equal(calls.length, 1, JSON.stringify(calls));
  assert(calls[0].ended && calls[0].asked === 1);
  const heard = fs.readFileSync(path.join(t.state, "heard.raw"));
  const x = new Int16Array(heard.buffer, heard.byteOffset, heard.length >> 1);
  let loud = 0;
  for (const v of x) loud += Math.abs(v) > 800;
  assert(loud > 24000 * 0.4, `届いた声が短い: ${loud}`);
}

const tests = {
  // 「Hey Muse」に続けた用件が、頭から届き、返事が出て、1回で終わる
  async call(t) {
    await t.enable();
    await t.talked();
  },
  // iPad の雑音を消す処理を通しても、同じようにやり取りできる
  async clean(t) {
    await t.page.evaluate(() => localStorage.setItem("mic-mode", "clean"));
    await t.page.reload();
    await sleep(2000);
    await t.enable();
    await t.talked();
  },
  // テレビの声だけでは、何も始まらない
  async tv(t) {
    await t.enable();
    await until("待ち受け", () => t.page.locator('#mic[aria-label="話す"]').isVisible());
    await sleep(12000);
    assert.equal(t.calls().length, 0);
    assert(await t.page.locator("#talk").isHidden());
  },
  // 声を登録すると、登録した人には反応し、別の人には反応しない
  async match(t) {
    await t.enable();
    await t.page.click("#settings");
    await t.page.click("text=登録を始める");
    await t.shot("enroll");
    await until("6つ録れる", () => t.page.getByText("だれの声ですか?").isVisible(), 45);
    await t.page.getByRole("button", { name: "自分", exact: true }).click();
    await until("登録", () => t.page.getByText("登録しました").isVisible());
    await t.page.getByLabel("登録した声だけに反応").click();     // 初めは、だれの声でも通す
    await until("オンになる", () => t.page.locator('[aria-label="登録した声だけに反応"][aria-checked="true"]').isVisible());
    await t.shot("registered");
    await t.page.getByLabel("戻る").click();
    // 録音の続き: 別の人の「Hey Muse」、本人の「Hey Muse」
    await until("本人に反応", () => t.page.locator("#talk").isVisible(), 40);
    await until("終わる", () => t.page.locator("#talk").isHidden(), 20);
    assert.equal(t.calls().length, 1);
    assert(t.log().includes("other voice"), "別の人の声を断った記録がない");
  },
  // マイクの受け取り方を比べて、よく聞こえたほうを選ぶ。数字と音は中継に残る
  async compare(t) {
    await t.page.click("#settings");
    await t.page.getByLabel("「Hey Muse」を聞く").click();
    await t.page.locator('[data-key="compare"]:not([disabled])').click();
    await until("言ってもらう", () => t.page.getByText("言ってください").isVisible());
    await t.shot("comparing");
    await until("結果", () => t.page.getByText("よく聞こえました").isVisible(), 60);
    await t.shot("compared");
    const recent = JSON.parse(fs.readFileSync(path.join(t.state, "recent.json"))).filter((r) => r.why === "test");
    assert.deepEqual(recent.map((r) => [r.mode, r.scores.length]), [["raw", 5], ["clean", 5]]);
    assert(recent[0].heard >= 3, JSON.stringify(recent));
    assert(fs.statSync(path.join(t.state, "test-raw.pcm")).size > 48000 * 15);
    assert.equal(t.calls().length, 0);
    await until("また待ち受ける", () => t.page.locator('#mic[aria-label="話す"]').isVisible());
  },
  // つないだマイクを選べて、選んだものを覚え、外れたら残ったものを使う
  async microphone(t) {
    await t.page.click("#settings");
    await t.page.getByLabel("「Hey Muse」を聞く").click();
    const pressed = () => t.page.locator('[data-key^="mic-"][aria-pressed="true"]').textContent();
    const names = await until("一覧", async () => { const n = await t.page.locator('[data-key^="mic-"]').allTextContents(); return n.length > 1 && n; });
    const other = names.find((n) => !n.includes("Default") && !n.includes("1"));
    await t.page.locator(`[data-key="mic-${other}"]`).click();
    await until("選んだ", async () => await pressed() === other);
    await until("棒が動く", () => t.page.evaluate(() => parseFloat(document.querySelector("#meter i").style.width) > 0));
    await t.shot("microphone");
    await t.page.reload();
    await sleep(3000);
    await t.page.click("#settings");
    await until("覚えている", async () => await pressed() === other);
    await t.page.evaluate((gone) => {
      const list = navigator.mediaDevices.enumerateDevices.bind(navigator.mediaDevices);
      navigator.mediaDevices.enumerateDevices = async () => (await list()).filter((d) => d.label !== gone);
      const open = navigator.mediaDevices.getUserMedia.bind(navigator.mediaDevices);
      navigator.mediaDevices.getUserMedia = (c) => open(c);
      navigator.mediaDevices.dispatchEvent(new Event("devicechange"));
    }, other);
    await until("外れた", async () => await pressed() !== other);
  },
  // 中継が止まっても家電は動かせて、戻ればつながり直す。押して話せる
  async lost(t) {
    await t.enable();
    await until("待ち受け", () => t.page.locator('#mic[aria-label="話す"]').isVisible());
    t.stopRelay();
    await until("印が変わる", () => t.page.locator('#mic[aria-label="声を使う"]').isVisible());
    await t.page.getByLabel("温度を上げる").first().click();
    await until("温度が届く", async () => (await (await fetch(`${t.url}/sent`)).text()).includes("ac {"));
    await t.startRelay();
    await until("つながり直す", () => t.page.locator('#mic[aria-label="話す"]').isVisible(), 20);
    await t.page.click("#mic");
    await until("押して話す", () => t.page.locator("#heard", { hasText: "聞いています" }).isVisible());
    await t.page.click("#hangup");
    await until("切れる", () => t.page.locator("#talk").isHidden());
  },
  // マイクを断られても、検出器が壊れていても、家電は動かせる
  async broken(t) {
    await t.page.route("**/hey-muse.wav", (r) => r.fulfill({ body: Buffer.alloc(64044) }));
    await t.enable();
    await until("知らせ", () => t.page.locator("#toast.show", { hasText: "検出が動きません" }).isVisible());
    await t.page.route("**/voice.js", (r) => r.abort());
    await t.page.reload();
    await t.page.getByRole("switch", { name: "照明" }).click();
    await until("照明が消える", async () => (await (await fetch(`${t.url}/sent`)).text()).includes("light {"));
  },
};

async function run(name, n) {
  const port = 8200 + n * 2, url = `http://127.0.0.1:${port}`;
  const state = fs.mkdtempSync(path.join(work, `${name}-`));
  const children = [];
  let relay, log = "";
  const t = { state, url, log: () => log,
    calls: () => { try { return JSON.parse(fs.readFileSync(path.join(state, "calls.json"))); } catch { return []; } },
    startRelay: async () => {
      relay = spawn(python, [path.join(__dirname, "serve.py"), state, model], { env: { ...process.env, VOICE_PORT: port + 1 } });
      relay.stderr.on("data", (d) => { log += d; });
      children.push(relay);
    },
    stopRelay: () => relay.kill("SIGKILL"),
    shot: (s) => t.page.screenshot({ path: path.join(work, `${s}.png`) }),
    talked: () => talked(t),
    enable: () => t.page.click("#mic"),
  };
  let browser;
  const errors = [];
  try {
    children.push(spawn(panel, ["-addr", `127.0.0.1:${port}`, "-voice", `127.0.0.1:${port + 1}`]));
    await t.startRelay();
    browser = await chromium.launch({ args: ["--use-fake-ui-for-media-stream", "--use-fake-device-for-media-stream",
      `--use-file-for-fake-audio-capture=${path.join(work, `mic-${name}.wav`)}%noloop`, "--autoplay-policy=no-user-gesture-required"] });
    t.page = await browser.newPage({ viewport: { width: 1210, height: 834 } });
    t.page.on("pageerror", (e) => errors.push(e.message));
    await until("画面", () => t.page.goto(`${url}/panel/`));
    await until("Muse", async () => { const s = await fetch(`${url}/api/voice`, { headers: { Origin: url } }); return s.status !== 502; });
    await until("印", () => t.page.locator("#mic").isVisible());
    await sleep(3000); // Muse につながるのを待つ
    await tests[name](t);
    assert.deepEqual(errors, []);
    console.log(`ok ${name}`);
    return true;
  } catch (err) {
    console.log(`NG ${name}: ${err.message}\n${errors.join("\n")}\n${log.split("\n").filter((l) => !l.includes("sherpa")).slice(-12).join("\n")}\n${JSON.stringify(t.calls())}`);
    await t.page?.screenshot({ path: path.join(work, `ng-${name}.png`) }).catch(() => {});
    return false;
  } finally {
    await browser?.close();
    children.forEach((c) => c.kill("SIGKILL"));
  }
}

Promise.all((names.length ? names : Object.keys(tests)).map(run)).then((r) => process.exit(r.every(Boolean) ? 0 : 1));
