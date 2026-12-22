const POLL_MS = 60_000;
// ＋/− を続けて押したとき、最後の値だけを1回で送るための待ち時間。
const AIRCON_DELAY_MS = 800;

const MODES = { warm: "暖房", cool: "冷房", dry: "除湿", blow: "送風", auto: "自動" };
const VALUES = { auto: "自動", swing: "スイング", still: "停止" };
const LIGHT = {
  on: "点灯", off: "消灯", "on-100": "全灯", "on-favorite": "お気に入り", night: "常夜灯", onoff: "点灯/消灯",
  "bright-up": "明るく", "bright-down": "暗く", "colortemp-up": "白く", "colortemp-down": "暖かく",
};
const TV = {
  power: "電源", "select-input-src": "入力切替", mute: "消音",
  "vol-up": "＋", "vol-down": "−", "ch-up": "＋", "ch-down": "−",
  up: "↑", down: "↓", left: "←", right: "→", ok: "決定",
  back: "戻る", home: "ホーム", "tv-schedule": "番組表", exit: "終了", tool: "ツール", menu: "メニュー",
  "input-terrestrial": "地デジ", "input-bs": "BS", "input-cs": "CS",
  blue: "青", red: "赤", green: "緑", yellow: "黄", d: "d データ",
  "rewind-10-sec": "10秒戻す", play: "再生", "forward-30-sec": "30秒送る",
  prev: "前へ", pause: "一時停止", stop: "停止", next: "次へ", record: "録画", "rec-list": "録画リスト",
  "program-info": "番組情報", display: "画面表示", "select-audio": "音声切替", "clear-sound": "クリア音声",
};
// 画面では記号だけのボタンに付ける、読み上げと通知用の名前。
const TV_FULL = {
  "vol-up": "音量を上げる", "vol-down": "音量を下げる", "ch-up": "次のチャンネル", "ch-down": "前のチャンネル",
  up: "上", down: "下", left: "左", right: "右",
};

const $ = (id) => document.getElementById(id);

let appliances = [];
let loading = false;
// エアコンごとの送信状況。draft は未送信、sending は送信中の変更。{ draft, sending, timer, offQueued }
const pending = new Map();
const rendered = new Map(); // 家電ID → 描画したときの内容

function el(tag, props = {}, ...children) {
  const node = document.createElement(tag);
  for (const [key, value] of Object.entries(props)) {
    if (value === undefined || value === false) continue;
    if (key.startsWith("on")) node.addEventListener(key.slice(2), value);
    else node.setAttribute(key, value === true ? "" : value);
  }
  node.append(...children.filter((c) => c != null));
  return node;
}

async function api(path, body) {
  let res;
  try {
    res = await fetch(path, body && {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  } catch {
    throw new Error("サーバーに接続できません。home-assistant が起動しているか確認してください");
  }
  const data = await res.json();
  if (!res.ok) throw new Error(data.error);
  return data;
}

let toastTimer;
function toast(text, failed = false) {
  $("toast").textContent = text;
  $("toast").className = failed ? "show failed" : "show";
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => $("toast").classList.remove("show"), failed ? 8000 : 2500);
}

function showError(text) {
  $("error").textContent = text ?? "";
  $("error").hidden = !text;
}

async function load(refresh = false) {
  if (loading) return;
  loading = true;
  $("refresh").disabled = true;
  try {
    const state = await api(refresh ? "api/state?refresh" : "api/state");
    const order = ["AC", "LIGHT", "TV"];
    const rank = (a) => (order.indexOf(a.type) + 1 || 99);
    appliances = (state.appliances ?? []).sort((x, y) => rank(x) - rank(y));
    renderSensors(state.devices ?? []);
    renderAppliances();
    const time = new Date(state.fetchedAt).toLocaleTimeString("ja-JP", { hour: "2-digit", minute: "2-digit" });
    $("updated").textContent = `${time} 時点`;
    showError(state.error && `最新の状態を取得できません。${state.error}`);
  } catch (err) {
    showError(err.message);
  } finally {
    loading = false;
    $("refresh").disabled = false;
  }
}

function renderSensors(devices) {
  $("sensors").replaceChildren(...devices.map((d) => {
    const events = d.newest_events ?? {};
    const values = [["te", "温度", "℃"], ["hu", "湿度", "%"], ["il", "照度", ""]].filter(([key]) => events[key]);
    return el("div", { class: "sensor" }, el("h2", {}, d.name),
      ...values.map(([key, label, unit]) => el("span", {}, `${label} `, el("b", {}, `${events[key].val}${unit}`))));
  }));
}

function renderAppliances() {
  const list = $("appliances");
  if (!appliances.length) {
    rendered.clear();
    list.replaceChildren(el("p", { class: "empty" }, "家電がありません。Nature Remo アプリで登録すると、ここに表示されます。"));
    return;
  }
  const ids = new Set(appliances.map((a) => a.id));
  for (const child of [...list.children]) {
    if (!ids.has(child.dataset.id)) child.remove();
  }
  for (const id of rendered.keys()) if (!ids.has(id)) rendered.delete(id);
  appliances.forEach((a, i) => {
    renderCard(a);
    const card = cardOf(a.id);
    if (list.children[i] !== card) list.insertBefore(card, list.children[i] ?? null);
  });
}

const cardOf = (id) => $("appliances").querySelector(`:scope > [data-id="${CSS.escape(id)}"]`);

// 変わったカードだけを描き直し、フォーカスと開閉の状態を引き継ぐ。
function renderCard(a) {
  const { draft, sending } = pending.get(a.id) ?? {};
  const content = JSON.stringify([a, draft, sending]);
  if (rendered.get(a.id) === content) return;
  rendered.set(a.id, content);

  const old = cardOf(a.id);
  const card = buildCard(a);
  if (!old) {
    $("appliances").append(card);
    return;
  }
  const focused = old.contains(document.activeElement) ? document.activeElement.dataset.key : undefined;
  old.querySelectorAll("details[open]").forEach((d) => {
    card.querySelector(`details[data-key="${CSS.escape(d.dataset.key)}"]`)?.setAttribute("open", "");
  });
  old.replaceWith(card);
  if (focused) card.querySelector(`[data-key="${CSS.escape(focused)}"]`)?.focus();
}

function update(next) {
  appliances = appliances.map((a) => (a.id === next.id ? next : a));
  renderCard(next);
}

function buildCard(a) {
  const card = el("article", { class: "card", "data-id": a.id });
  const status = el("span", { class: "status" });
  card.append(el("header", {}, el("h2", {}, a.nickname), status));
  if (a.settings && a.aircon) buildAircon(card, status, a);
  if (a.light) buildLight(card, status, a);
  if (a.tv) buildTV(card, a);
  if (a.signals?.length) {
    const buttons = a.signals.map((s) => pressButton(a, "signal", s.id, s.name));
    card.append(el("div", { class: "grid" }, ...buttons));
  }
  if (card.children.length === 1) card.append(el("p", { class: "note" }, "この家電の操作にはまだ対応していません。"));
  return card;
}

// ---- エアコン ----

function buildAircon(card, status, a) {
  const { draft = {}, sending = {} } = pending.get(a.id) ?? {};
  const running = isRunning(a);
  const view = { ...a.settings, ...sending, ...draft };
  const range = a.aircon.range.modes[view.mode] ?? {};
  card.classList.add(running ? "running" : "stopped");
  card.dataset.mode = view.mode;
  status.textContent = running ? "運転中" : "停止中";

  const temps = (range.temp ?? []).filter((t) => t !== "").sort((x, y) => x - y);
  if (temps.length) {
    const at = temps.indexOf(view.temp);
    const step = (delta, label, text) => {
      // 範囲外や不明のときは、どちらを押しても選べる値の中央から始める。
      const next = at < 0 ? temps[Math.floor(temps.length / 2)] : temps[at + delta];
      return el("button", {
        type: "button", "aria-label": label, "data-key": label, disabled: next === undefined,
        onclick: () => change(a.id, { temp: next }),
      }, text);
    };
    const offset = view.mode === "auto" && Number(temps[0]) < 0; // 自動は温度ではなく補正値の機種がある
    const text = at < 0 ? "--" : offset && view.temp > 0 && view.temp < 10 ? `+${view.temp}` : view.temp;
    card.append(el("div", { class: "temp" },
      step(-1, "温度を下げる", "−"),
      el("output", {}, text, offset ? null : el("small", {}, "℃")),
      step(1, "温度を上げる", "＋")));
  }

  const order = Object.keys(MODES);
  const modes = Object.keys(a.aircon.range.modes)
    .sort((x, y) => (order.indexOf(x) + 1 || 99) - (order.indexOf(y) + 1 || 99));
  card.append(el("div", { class: "row", role: "group", "aria-label": "運転モード" },
    ...modes.map((m) => el("button", {
      type: "button", "data-key": `mode-${m}`, "aria-pressed": String(m === view.mode),
      onclick: () => m !== view.mode && change(a.id, { mode: m }),
    }, MODES[m] ?? m))));

  for (const [key, label] of [["vol", "風量"], ["dir", "風向(上下)"], ["dirh", "風向(左右)"]]) {
    const options = (range[key] ?? []).filter((v) => v !== "");
    if (options.length < 2) continue;
    const select = el("select", { "data-key": key, onchange: (e) => change(a.id, { [key]: e.target.value }) },
      ...(options.includes(view[key]) ? [] : [el("option", { value: "", disabled: true, selected: true }, "--")]),
      ...options.map((v) => el("option", { value: v, selected: v === view[key] }, VALUES[v] ?? v)));
    card.append(el("label", { class: "field" }, el("span", {}, label), select));
  }

  if (!running && Object.keys(draft).length) {
    card.append(el("p", { class: "note" }, "変更は「運転を開始」を押すと送信します。"));
  }
  card.append(el("button", {
    type: "button", "data-key": "power", class: running ? undefined : "primary",
    disabled: !running && Boolean(pending.get(a.id)?.sending),
    onclick: () => sendAircon(a.id, running),
  }, running ? "停止" : "運転を開始"));
}

const isRunning = (a) => a.settings.button !== "power-off";
const byId = (id) => appliances.find((a) => a.id === id);

function change(id, patch) {
  const a = byId(id);
  const p = pending.get(id) ?? {};
  pending.set(id, p);
  // 選べる温度や風量はモードごとに違うので、モードを変えたら他の変更は捨てる。
  p.draft = patch.mode ? patch : { ...p.draft, ...patch };
  renderCard(a);
  // 停止中に送ると電源が入ってしまうため、運転開始まで送らない。
  if (isRunning(a)) schedule(id);
}

function schedule(id) {
  const p = pending.get(id);
  clearTimeout(p.timer);
  p.timer = setTimeout(() => {
    // 待っている間に停止していたら、送ると電源が入ってしまうので送らない。
    const a = byId(id);
    if (a && isRunning(a)) sendAircon(id);
  }, AIRCON_DELAY_MS);
}

// off が false なら、未送信の変更を送る(停止中なら電源が入る)。
async function sendAircon(id, off = false) {
  const p = pending.get(id) ?? {};
  pending.set(id, p);
  clearTimeout(p.timer);
  if (p.sending) {
    p.offQueued ||= off; // 変更は draft に残っているので、停止だけ覚えておく
    return;
  }
  p.sending = off ? {} : (p.draft ?? {});
  p.draft = undefined;
  const request = { id, ...p.sending, off };
  renderCard(byId(id));

  let ok = false;
  let result;
  try {
    result = await api("api/aircon", request);
    ok = true;
  } catch (err) {
    toast(`${byId(id)?.nickname ?? "エアコン"}: ${err.message}`, true);
  }
  p.sending = undefined;
  const offQueued = p.offQueued;
  p.offQueued = false;
  if (!ok) p.draft = undefined;
  if (ok) {
    update(result);
    toast(`${result.nickname}: ${off ? "停止" : "設定"}を送信しました`);
  } else if (byId(id)) {
    renderCard(byId(id));
  }
  // 停止は、直前の送信が失敗していても必ず送る。
  if (offQueued) sendAircon(id, true);
  else if (ok && p.draft && isRunning(result)) schedule(id);
}

// ---- 照明・テレビ・学習リモコン ----

function pressButton(a, kind, button, text, { full = text, ...props } = {}) {
  return el("button", {
    type: "button", "data-button": button, "data-key": `${kind}-${button}`,
    "aria-label": full === text ? undefined : full,
    ...props,
    onclick: async (e) => {
      const target = e.currentTarget;
      target.disabled = true; // トグル式のボタンの二重送信を防ぐ
      try {
        const next = await api("api/press", { id: a.id, kind, button });
        toast(`${a.nickname}: 「${full}」を送信しました`);
        target.disabled = false;
        update(next);
      } catch (err) {
        target.disabled = false;
        toast(`${a.nickname}: ${err.message}`, true);
      }
    },
  }, text);
}

function buildLight(card, status, a) {
  const names = a.light.buttons.map((b) => b.name);
  const power = a.light.state?.power;
  status.textContent = { on: "点灯中", off: "消灯中" }[power] ?? "";
  const make = (name) => pressButton(a, "light", name, LIGHT[name] ?? name,
    name === "on" || name === "off" ? { "aria-pressed": String(power === name), class: name === "on" ? "lamp-on" : undefined } : {});
  const main = ["on", "off"].filter((n) => names.includes(n));
  const rest = names.filter((n) => !main.includes(n));
  if (main.length) card.append(el("div", { class: "row big" }, ...main.map(make)));
  if (rest.length) card.append(el("div", { class: "grid" }, ...rest.map(make)));
}

function buildTV(card, a) {
  const left = new Set(a.tv.buttons.map((b) => b.name));
  const take = (...names) => names.filter((n) => left.delete(n)).map((n) =>
    pressButton(a, "tv", n, TV[n] ?? n.replace(/^ch-(\d+)$/, "$1"), {
      full: TV_FULL[n] ?? TV[n] ?? n.replace(/^ch-(\d+)$/, "$1チャンネル"),
    }));
  const group = (cls, buttons) => buttons.length ? el("div", { class: cls }, ...buttons) : null;
  const more = (title, buttons) => buttons.length
    ? el("details", { "data-key": title }, el("summary", {}, title), group("grid", buttons)) : null;
  const rocker = (title, buttons) => buttons.length
    ? el("div", {}, el("h3", {}, title), group("row", buttons)) : null;

  const parts = [
    group("row big", take("power", "select-input-src", "mute")),
    group("rockers", [rocker("音量", take("vol-down", "vol-up")), rocker("チャンネル", take("ch-down", "ch-up"))].filter(Boolean)),
    group("row", take("input-terrestrial", "input-bs", "input-cs")),
    more("チャンネル番号", take(...Array.from({ length: 12 }, (_, i) => `ch-${i + 1}`))),
  ];
  const pad = group("pad", take("up", "left", "ok", "right", "down"));
  const menu = group("grid", take("back", "home", "tv-schedule", "menu", "tool", "exit"));
  if (pad || menu) {
    parts.push(el("details", { "data-key": "menu" }, el("summary", {}, "メニュー操作"),
      el("div", { class: "card-part" }, ...[pad, menu].filter(Boolean))));
  }
  parts.push(more("再生と録画", take("rewind-10-sec", "play", "forward-30-sec", "prev", "pause", "next", "stop", "record", "rec-list")));
  parts.push(more("その他", take(...left)));
  card.append(...parts.filter(Boolean));
}

$("refresh").addEventListener("click", () => load(true));
document.addEventListener("visibilitychange", () => document.hidden || load());
setInterval(() => document.hidden || load(), POLL_MS);
load();
