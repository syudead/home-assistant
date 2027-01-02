// 声の画面。会話の帯と、声の登録。
import { $, el, icon, button, iconButton, toggle, row, replace, toast } from "./dom.js";
import { Voice } from "./voice.js";

const PHRASES = ["Hey Muse", "Hey Muse、\n電気を消して", "Hey Muse、\n暖房を23度にして", "Hey Muse、\n明日の天気は?", "Hey Muse、\nテレビの音を下げて", "Hey Muse、\n録画の続きを見せて"];
const LOUD = 3;            // 静かなときの何倍なら声とみなすか
const PAUSE_MS = 900;      // これだけ黙ったら、1言の終わり
const LONGEST_MS = 8000;
const LINGER_MS = 5000;    // 返事の文を、終わったあとも出しておく長さ

const remember = (on) => { try { localStorage.setItem("voice", on ? "on" : "off"); } catch { /* 次に開いたときに押し直すだけ */ } };
const wanted = () => { try { return localStorage.getItem("voice") === "on"; } catch { return false; } };

export async function startVoice({ store, standby }) {
  const settings = $("settings");
  if ((await fetch("/api/voice")).status === 404) {
    settings.onclick = () => toast("声の中継を入れていません");
    return;
  }
  const voice = new Voice();
  const muse = () => ({ unpaired: "Muse に登録していません", waiting: "Muse につないでいます" })[voice.server?.muse] ?? (voice.server ? "" : "NAS の声の中継につながっていません");

  // ---- マイクの印 ----

  let told = "";
  function show() {
    const ready = voice.on && !voice.blocked && voice.wake && !muse();
    $("mic").hidden = false;
    $("mic").replaceChildren(icon(ready ? "mic" : "mic-off"));
    $("mic").classList.toggle("danger", !ready && wanted() && !voice.starting);
    $("mic").setAttribute("aria-label", ready ? "話す" : "声を使う");
    // 使えていたのに使えなくなったら、気づけるように1度だけ出す
    const problem = wanted() && !voice.starting ? voice.problem : "";
    if (problem && problem !== told) toast(problem);
    told = problem;
    if (!$("voices").hidden) renderPage();
  }

  $("mic").onclick = async () => {
    remember(true);
    if (!voice.on) return voice.start();
    voice.resume();
    if (muse()) return toast(muse());
    if (voice.problem) toast(voice.problem);
    voice.call();
  };
  addEventListener("pointerup", () => voice.resume());

  // ---- 会話 ----

  let hide;
  const strip = (on) => { clearTimeout(hide); $("talk").hidden = !on; standby.busy(on); };
  voice.addEventListener("call", ({ detail: { state } }) => {
    if ($("talk").hidden) $("said").textContent = "";
    strip(true);
    $("hangup").hidden = false;
    if (state === "listening") $("heard").textContent = "聞いています";
    else if ($("heard").textContent === "聞いています") $("heard").textContent = "";
    if (state !== "listening") store.load(); // Muse が動かした家電を映す
  });
  voice.addEventListener("heard", ({ detail }) => { $("heard").textContent = detail.text; $("said").textContent = ""; });
  voice.addEventListener("said", ({ detail }) => { $("said").textContent = detail.text; });
  voice.addEventListener("end", ({ detail }) => {
    store.load();
    $("hangup").hidden = true;
    if ($("heard").textContent === "聞いています") $("heard").textContent = "";
    if (detail.error) toast(detail.error);
    clearTimeout(hide);
    hide = setTimeout(() => strip(false), $("said").textContent && detail.why !== "hung up" ? LINGER_MS : 0);
  });
  $("hangup").onclick = () => voice.hangup();

  // ---- 声の登録 ----

  let step = null;       // 登録の途中なら { index, problem, recording }
  let done = false;
  let comparing = null;  // 聞こえ方を調べている間は { say, n, of }
  let compared = null;   // その結果

  async function compare() {
    stopStep();
    compared = null;
    comparing = { n: 0, of: 10 };
    renderPage();
    try {
      compared = await voice.compare((now, n, of) => { if (comparing) { comparing = { say: now, n, of }; renderPage(); } });
    } catch (err) { toast(err.message); }
    comparing = null;
    renderPage();
  }

  function renderPage() {
    const s = voice.server ?? { voices: [], only: false, level: 3, match: false };
    const say = [];
    if (comparing) {
      const { say: now, n, of } = comparing;
      say.push(el("div", { class: "sub" }, n ? `${Math.max(1, n)} / ${of}` : "離れた、いつもの場所で"),
        el("div", { class: "phrase" }, now ? "「Hey Muse」と\n言ってください" : "少し待ってください"),
        button("やめる", () => { voice.stopCompare(); comparing = null; renderPage(); }));
    } else if (compared) {
      const line = (name, { heard, scores }) => `${name}: ${scores.length}回のうち${heard}回`;
      say.push(el("div", { class: "phrase" }, voice.mode === "clean" ? "雑音を消すほうが\nよく聞こえました" : "雑音を消さないほうが\nよく聞こえました"),
        el("div", { class: "sub" }, `${line("消す", compared.clean)}、${line("消さない", compared.raw)}。よいほうにしました`),
        button("閉じる", () => { compared = null; renderPage(); }, { class: "main" }));
    } else if (step?.naming) {
      say.push(el("div", { class: "phrase" }, "だれの声ですか?"), el("div", { class: "stack" },
        ["自分", "家族1", "家族2", "家族3"].filter((n) => !s.voices.some((v) => v.name === n)).map((n) => button(n, () => { voice.save(n); step = null; done = true; renderPage(); }))));
    } else if (step) {
      say.push(el("div", { class: "sub" }, step.problem || `${step.index + 1} / ${PHRASES.length}`),
        el("div", { class: "phrase" }, PHRASES[step.index]),
        el("div", { class: "level" }, el("i")),
        button("やめる", () => { stopStep(); renderPage(); }));
    } else {
      const problem = !voice.on ? voice.problem || "マイクを使っていません" : !s.match ? (voice.server ? "この NAS では声の判定を使えません" : muse()) : "";
      say.push(el("div", { class: "phrase" }, done ? "登録しました" : s.voices.length ? "" : "登録しなくても、\nだれの声でも使えます"),
        problem ? el("div", { class: "sub" }, problem) : null,
        !voice.on ? button("マイクを使う", () => { remember(true); voice.start(); }, { class: "main" })
          : button(s.voices.length ? "声を追加" : "登録を始める", begin, { class: "main", disabled: !s.match || s.voices.length >= 4 }));
    }
    const level = el("input", { type: "range", min: "1", max: "5", value: String(s.level), "aria-label": "判定の厳しさ", "data-key": "level", onchange: (e) => voice.settings(s.only, Number(e.target.value)) });
    const side = [
      row("「Hey Muse」を聞く", toggle("「Hey Muse」を聞く", voice.on, (on) => { remember(on); if (on) voice.start(); else voice.stop(); })),
      row("登録した声だけに反応", toggle("登録した声だけに反応", s.only, (on) => {
        if (on && !s.voices.length) { toast("先に声を登録してください"); return renderPage(); }
        voice.settings(on, s.level);
      })),
      s.only ? el("div", { class: "field" }, el("div", {}, "判定の厳しさ"), level) : null,
      ...s.voices.map((v) => row(v.name, button("削除", () => confirm(`「${v.name}」の声を削除しますか?`) && voice.remove(v.id), { class: "danger", "data-key": `remove-${v.id}` }))),
      ...(voice.on ? [
        voice.microphones.length > 1
          ? el("div", { class: "field" }, el("div", {}, "マイク"), el("div", { class: "stack tall" }, voice.microphones.map((name) =>
            button(name, () => voice.pick(name), { "aria-pressed": String(name === voice.microphone), "data-key": `mic-${name}` }))))
          : row("マイク", el("span", { class: "sub" }, voice.microphone)),
        el("div", { class: "level", id: "meter", role: "img", "aria-label": "マイクの音の大きさ" }, el("i")),
        el("div", { class: "sub note" }, "使いたいマイクを指で軽くこすって、棒が大きく動けば、そのマイクの音が入っています"),
      ] : []),
      row("雑音を消す", toggle("雑音を消す", voice.mode === "clean", (on) => voice.use(on ? "clean" : "raw"))),
      row("聞こえ方を調べる", button("始める", compare, { "data-key": "compare", disabled: !voice.on || !voice.wake || !!muse() || !!comparing })),
      el("div", { class: "sub note" }, "テレビをつけたまま、「Hey Muse」を10回言って比べます。その間の音は NAS に残り、3日で消えます"),
      row("Muse", el("span", { class: "sub" }, muse() || "つながっています")),
    ];
    replace($("voices"), el("header", {}, iconButton("back", "戻る", close, { class: "icon" }), el("h1", {}, "声")),
      el("div", { class: "cols" }, el("div", { class: "say" }, say), el("div", { class: "side" }, side)));
  }

  function begin() { done = false; listen(0); }

  function listen(index, problem = "") {
    step = { index, problem, at: performance.now(), floor: 0.01, spoke: 0, quiet: 0 };
    voice.enroll(index);
    renderPage();
  }
  function stopStep() { if (step && !step.naming && !step.sent) voice.cancelEnroll(); step = null; }

  // 言い終わりは、自動で見つける
  voice.addEventListener("level", ({ detail: level }) => {
    if (!step || step.sent) return;
    const now = performance.now();
    const loud = level > Math.max(0.004, step.floor * LOUD);
    if (!loud) step.floor += (level - step.floor) * 0.1;
    if (loud) { step.spoke += 1; step.quiet = now; }
    const bar = $("voices").querySelector(".say .level i");
    if (bar) bar.style.width = `${Math.min(100, Math.max(0, (Math.log10(level + 1e-6) + 3) * 45))}%`;
    if ((step.spoke > 15 && now - step.quiet > PAUSE_MS) || now - step.at > LONGEST_MS) { step.sent = true; voice.enrolled(); }
  });
  voice.addEventListener("enrolled", ({ detail }) => {
    if (!step || step.index !== detail.index) return;
    if (detail.problem) listen(step.index, `${detail.problem}。もう一度`);
    else if (step.index + 1 < PHRASES.length) listen(step.index + 1);
    else { step = { naming: true }; renderPage(); }
  });

  voice.addEventListener("meter", ({ detail: db }) => {
    const bar = $("meter")?.firstElementChild;
    if (bar) bar.style.width = `${Math.min(100, Math.max(0, (db + 80) * 1.4))}%`;
  });

  function open() { done = false; voice.metering = true; $("voices").hidden = false; renderPage(); }
  function close() { stopStep(); voice.stopCompare(); comparing = compared = null; voice.metering = false; $("voices").hidden = true; }
  settings.onclick = open;

  voice.addEventListener("change", show);
  voice.connect();
  show();
  if (wanted()) voice.start();
  document.addEventListener("visibilitychange", () => { if (!document.hidden && wanted() && !voice.on) voice.start(); });
  setInterval(() => voice.blocked && show(), 2000);
}
