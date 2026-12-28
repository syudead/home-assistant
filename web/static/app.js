const POLL_MS = 60_000;
// ＋/− を続けて押したとき、最後の値だけを1回で送るための待ち時間。
const CLIMATE_DELAY_MS = 800;

const BRIGHTNESS_DELAY_MS = 400;

// 記号で出すボタン。読み上げと通知には機器が付けた名前を使う。
const SYMBOLS = {
  "volume-up": "＋", "volume-down": "−", "channel-up": "＋", "channel-down": "−",
  up: "↑", down: "↓", left: "←", right: "→",
};

const $ = (id) => document.getElementById(id);

let devices = []; // 操作できる機器
let loading = false;
// 温度調整の送信状況。draft は未送信、sending は送信中の変更。{ draft, sending, timer, offQueued }
const pending = new Map();
const dimming = new Map(); // 明るさの送信状況。{ value, timer, sending }
const rendered = new Map(); // 機器ID → 描画したときの内容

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
    const all = state.devices ?? [];
    const rank = (d) => (d.climate ? 0 : d.power || d.brightness ? 1 : 2);
    devices = all.filter((d) => !isSensor(d)).sort((x, y) => rank(x) - rank(y));
    renderSensors(all.filter(isSensor));
    renderDevices(Boolean(state.errors?.length));
    $("updated").textContent = state.fetchedAt ? `${clock(state.fetchedAt)} 時点` : "";
    showError(state.errors?.join("\n"));
  } catch (err) {
    showError(err.message);
  } finally {
    loading = false;
    $("refresh").disabled = false;
  }
}

const clock = (time) => new Date(time).toLocaleTimeString("ja-JP", { hour: "2-digit", minute: "2-digit" });
const isSensor = (d) => Boolean(d.measurements) && !(d.power || d.climate || d.brightness || d.buttons);

function measurements(d) {
  return (d.measurements ?? []).map((m) => el("span", {}, `${m.name} `,
    el("b", {}, m.value === null ? new Date(m.at).toLocaleString("ja-JP", { month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" }) : `${m.value}${m.unit}`)));
}

function renderSensors(sensors) {
  $("sensors").replaceChildren(...sensors.map((d) =>
    el("div", { class: "sensor" }, el("h2", {}, d.name), ...measurements(d))));
}

function renderDevices(failed) {
  const list = $("devices");
  if (!devices.length) {
    rendered.clear();
    list.replaceChildren(el("p", { class: "empty" }, failed ? "機器を取得できていません。" : "操作できる機器がありません。"));
    return;
  }
  const ids = new Set(devices.map((d) => d.id));
  for (const child of [...list.children]) {
    if (!ids.has(child.dataset.id)) child.remove();
  }
  for (const id of rendered.keys()) if (!ids.has(id)) rendered.delete(id);
  devices.forEach((d, i) => {
    renderCard(d);
    const card = cardOf(d.id);
    if (list.children[i] !== card) list.insertBefore(card, list.children[i] ?? null);
  });
}

const cardOf = (id) => $("devices").querySelector(`:scope > [data-id="${CSS.escape(id)}"]`);

// 変わったカードだけを描き直し、フォーカスと開閉の状態を引き継ぐ。
function renderCard(d) {
  const { draft, sending } = pending.get(d.id) ?? {};
  const content = JSON.stringify([d, draft, sending, dimming.get(d.id)?.value]);
  if (rendered.get(d.id) === content) return;
  rendered.set(d.id, content);

  const old = cardOf(d.id);
  const card = buildCard(d);
  if (!old) {
    $("devices").append(card);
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
  devices = devices.map((d) => (d.id === next.id ? next : d));
  renderCard(next);
}

const byId = (id) => devices.find((d) => d.id === id);
const send = (id, command) => api("api/send", { id, ...command });

// 機器の種類は見ない。できることに合わせて部品を並べる。
function buildCard(d) {
  const card = el("article", { class: "card", "data-id": d.id });
  card.append(el("header", {}, el("h2", {}, d.name), el("span", { class: "status" }, statusText(d))));
  if (d.measurements) card.append(el("div", { class: "sensor" }, ...measurements(d)));
  if (d.climate) buildClimate(card, d);
  else if (d.power) buildPower(card, d);
  if (d.brightness) buildBrightness(card, d);
  if (d.volume) buildVolume(card, d);
  if (d.channels) buildChannels(card, d);
  if (d.opensURL) buildOpenURL(card, d);
  if (d.buttons) buildButtons(card, d);
  if (card.children.length === 1) card.append(el("p", { class: "note" }, "この機器の操作にはまだ対応していません。"));
  return card;
}

const isKnown = (d) => d.certainty !== "unknown";

function statusText(d) {
  if (!d.power || !isKnown(d)) return "";
  const text = d.climate ? (d.power.on ? "運転中" : "停止中") : (d.power.on ? "オン" : "オフ");
  if (d.certainty === "estimated") return `${text}(推定)`;
  return d.app ? `${text}・${d.app.name}` : text;
}

// 押している間は無効にして、二重送信を防ぐ。
function sendButton(d, command, name, text, props = {}) {
  return el("button", {
    type: "button", "aria-label": name === text ? undefined : name, ...props,
    onclick: async (e) => {
      const target = e.currentTarget;
      target.disabled = true;
      try {
        const next = await send(d.id, command);
        toast(`${d.name}: 「${name}」を送信しました`);
        target.disabled = false;
        update(next);
      } catch (err) {
        target.disabled = false;
        toast(`${d.name}: ${err.message}`, true);
      }
    },
  }, text);
}

// ---- 電源・明るさ ----

function buildPower(card, d) {
  card.append(el("div", { class: "row big", role: "group", "aria-label": "電源" },
    ...[[true, "オン"], [false, "オフ"]].map(([on, text]) => sendButton(d, { power: on }, text, text, {
      "data-key": `power-${on}`, "aria-pressed": String(isKnown(d) && d.power.on === on),
    }))));
}

function buildBrightness(card, d) {
  const value = dimming.get(d.id)?.value ?? (isKnown(d) ? d.brightness.percent : undefined);
  const output = el("output", {}, value === undefined ? "--" : `${value}%`);
  card.append(el("label", { class: "field dimmer" }, el("span", {}, "明るさ"),
    el("input", {
      type: "range", min: "0", max: "100", value: String(value ?? 50), "data-key": "brightness",
      oninput: (e) => { output.textContent = `${e.target.value}%`; },
      onchange: (e) => setBrightness(d.id, Number(e.target.value)),
    }), output));
}

function setBrightness(id, value) {
  const p = dimming.get(id) ?? {};
  dimming.set(id, p);
  p.value = value;
  clearTimeout(p.timer);
  p.timer = setTimeout(() => sendBrightness(id), BRIGHTNESS_DELAY_MS);
}

async function sendBrightness(id) {
  const p = dimming.get(id);
  if (p.sending) return; // 終わったときに、最後の値を送る
  p.sending = true;
  const value = p.value;
  const name = byId(id)?.name;
  let result;
  try {
    result = await send(id, { brightness: value });
    toast(`${name}: 明るさ ${value}% を送信しました`);
  } catch (err) {
    toast(`${name}: ${err.message}`, true);
  }
  p.sending = false;
  if (result && p.value !== value) {
    clearTimeout(p.timer);
    sendBrightness(id);
    return;
  }
  clearTimeout(p.timer);
  dimming.delete(id);
  rendered.delete(id); // 失敗したら、動かしたつまみを元に戻す
  if (result) update(result);
  else if (byId(id)) renderCard(byId(id));
}

// ---- 音量・チャンネル・URL ----

// 送っている間は無効にする。終わったら、機器が返した状態に合わせる。
async function sendFrom(d, input, command, done) {
  input.disabled = true;
  let result;
  try {
    result = await send(d.id, command);
    toast(`${d.name}: ${done}`);
  } catch (err) {
    toast(`${d.name}: ${err.message}`, true);
  }
  input.disabled = false;
  rendered.delete(d.id); // 失敗したら、動かしたつまみや選択を元に戻す
  if (result) update(result);
  else if (byId(d.id)) renderCard(byId(d.id));
  return Boolean(result);
}

function buildVolume(card, d) {
  const { level, max, muted } = d.volume;
  const output = el("output", {}, muted ? "消音中" : String(level));
  card.append(el("label", { class: "field dimmer" }, el("span", {}, "音量"),
    el("input", {
      type: "range", min: "0", max: String(max), value: String(level), "data-key": "volume",
      oninput: (e) => { output.textContent = e.target.value; },
      onchange: (e) => {
        const volume = Number(e.target.value);
        sendFrom(d, e.target, { volume }, `音量を ${volume} にしました`);
      },
    }), output));
}

function buildChannels(card, d) {
  card.append(el("label", { class: "field" }, el("span", {}, "放送"),
    el("select", {
      "data-key": "channel",
      onchange: (e) => {
        const name = e.target.selectedOptions[0].textContent;
        sendFrom(d, e.target, { channel: e.target.value }, `「${name}」を送信しました`);
      },
    }, el("option", { value: "", disabled: true, selected: true }, "選ぶ"),
      ...d.channels.map((c) => el("option", { value: c.id }, c.name)))));
}

const urls = new Map(); // 入力の途中で描き直しても消えないように覚えておく

function buildOpenURL(card, d) {
  const input = el("input", {
    type: "url", name: "url", required: true, placeholder: "https://…", autocomplete: "off",
    value: urls.get(d.id) ?? "", "data-key": "url", "aria-label": "動画の URL",
    oninput: (e) => urls.set(d.id, e.target.value),
  });
  card.append(el("form", {
    class: "open-url",
    onsubmit: async (e) => {
      e.preventDefault();
      urls.set(d.id, input.value);
      if (await sendFrom(d, input, { url: input.value }, "URL を送信しました")) {
        urls.delete(d.id);
        rendered.delete(d.id);
        renderCard(byId(d.id));
      }
    },
  }, input, el("button", { "data-key": "open-url" }, "開く")));
}

// ---- 温度調整 ----

// 電源を切れない機器は、いつも運転中として扱う。
const isRunning = (d) => !d.power || (isKnown(d) && d.power.on);

function buildClimate(card, d) {
  const { draft = {}, sending = {} } = pending.get(d.id) ?? {};
  const running = isRunning(d);
  const view = { ...d.climate, ...sending, ...draft };
  const mode = d.climate.modes.find((m) => m.id === view.mode) ?? {};
  card.classList.add(running ? "running" : "stopped");
  card.dataset.mode = view.mode;

  const temps = mode.temps ?? [];
  if (temps.length) {
    const at = temps.indexOf(view.temp);
    const step = (delta, label, text) => {
      // 範囲外や不明のときは、どちらを押しても選べる値の中央から始める。
      const next = at < 0 ? temps[Math.floor(temps.length / 2)] : temps[at + delta];
      return el("button", {
        type: "button", "aria-label": label, "data-key": label, disabled: next === undefined,
        onclick: () => change(d.id, { temp: next }),
      }, text);
    };
    const text = at < 0 ? "--" : mode.tempRelative && view.temp > 0 ? `+${view.temp}` : String(view.temp);
    card.append(el("div", { class: "temp" },
      step(-1, "温度を下げる", "−"),
      el("output", {}, text, mode.tempRelative ? null : el("small", {}, d.climate.tempUnit)),
      step(1, "温度を上げる", "＋")));
  }

  if (d.climate.modes.length > 1) {
    card.append(el("div", { class: "row", role: "group", "aria-label": "運転モード" },
      ...d.climate.modes.map((m) => el("button", {
        type: "button", "data-key": `mode-${m.id}`, "aria-pressed": String(m.id === view.mode),
        onclick: () => m.id !== view.mode && change(d.id, { mode: m.id }),
      }, m.name))));
  }

  for (const [key, label, options] of [
    ["fan", "風量", mode.fans], ["dirV", "風向(上下)", mode.dirsV], ["dirH", "風向(左右)", mode.dirsH],
  ]) {
    if ((options ?? []).length < 2) continue;
    const known = options.some((o) => o.id === view[key]);
    card.append(el("label", { class: "field" }, el("span", {}, label),
      el("select", { "data-key": key, onchange: (e) => change(d.id, { [key]: e.target.value }) },
        ...(known ? [] : [el("option", { value: "", disabled: true, selected: true }, "--")]),
        ...options.map((o) => el("option", { value: o.id, selected: o.id === view[key] }, o.name)))));
  }

  if (!d.power) return;
  if (!running && Object.keys(draft).length) {
    card.append(el("p", { class: "note" }, "変更は「運転を開始」を押すと送信します。"));
  }
  if (!running) {
    card.append(el("button", {
      type: "button", "data-key": "power", class: "primary", disabled: Boolean(pending.get(d.id)?.sending),
      onclick: () => sendClimate(d.id, true),
    }, "運転を開始"));
  }
  if (running || !isKnown(d)) {
    card.append(el("button", {
      type: "button", "data-key": running ? "power" : "power-off", onclick: () => sendClimate(d.id, false),
    }, "停止"));
  }
}

function change(id, patch) {
  const d = byId(id);
  const p = pending.get(id) ?? {};
  pending.set(id, p);
  // 選べる温度や風量はモードごとに違うので、モードを変えたら他の変更は捨てる。
  p.draft = patch.mode ? patch : { ...p.draft, ...patch };
  renderCard(d);
  // 停止中に設定を送ると電源が入る機器があるため、運転開始まで送らない。
  if (isRunning(d)) schedule(id);
}

function schedule(id) {
  const p = pending.get(id);
  clearTimeout(p.timer);
  p.timer = setTimeout(() => {
    // 待っている間に停止していたら送らない。
    const d = byId(id);
    if (d && isRunning(d)) sendClimate(id);
  }, CLIMATE_DELAY_MS);
}

// 未送信の変更を送る。power は true なら運転開始、false なら停止だけ、省略なら電源はそのまま。
async function sendClimate(id, power) {
  const p = pending.get(id) ?? {};
  pending.set(id, p);
  clearTimeout(p.timer);
  const off = power === false;
  if (p.sending) {
    p.offQueued ||= off; // 変更は draft に残っているので、停止だけ覚えておく
    return;
  }
  p.sending = off ? {} : (p.draft ?? {});
  p.draft = undefined;
  const command = { power };
  if (Object.keys(p.sending).length) command.climate = p.sending;
  renderCard(byId(id));

  let result;
  try {
    result = await send(id, command);
  } catch (err) {
    toast(`${byId(id)?.name ?? "機器"}: ${err.message}`, true);
  }
  p.sending = undefined;
  const offQueued = p.offQueued;
  p.offQueued = false;
  if (result) {
    update(result);
    toast(`${result.name}: ${off ? "停止" : "設定"}を送信しました`);
  } else {
    p.draft = undefined;
    if (byId(id)) renderCard(byId(id));
  }
  // 停止は、直前の送信が失敗していても必ず送る。
  if (offQueued) sendClimate(id, false);
  else if (result && p.draft && isRunning(result)) schedule(id);
}

// ---- ボタン ----

function buildButtons(card, d) {
  const groups = Map.groupBy(d.buttons, (b) => b.group ?? "");
  card.append(...layoutButtons(d, groups.get("") ?? []));
  for (const [title, buttons] of groups) {
    if (!title) continue;
    card.append(el("details", { "data-key": `group-${title}` }, el("summary", {}, title),
      el("div", { class: "card-part" }, ...layoutButtons(d, buttons))));
  }
}

// 役割の分かるボタンは決まった形に並べ、残りは格子に並べる。
function layoutButtons(d, buttons) {
  const left = new Set(buttons);
  const take = (...roles) => roles.flatMap((role) => {
    const found = buttons.find((b) => b.role === role);
    left.delete(found);
    return found ?? [];
  }).map(make);
  const make = (b) => sendButton(d, { button: b.id }, b.name, SYMBOLS[b.role] ?? b.name,
    { "data-key": `button-${b.id}`, "data-role": b.role });
  const group = (cls, nodes) => (nodes.length ? el("div", { class: cls }, ...nodes) : null);
  const rocker = (title, nodes) => (nodes.length ? el("div", {}, el("h3", {}, title), group("row", nodes)) : null);

  return [
    group("row big", take("power", "input", "mute")),
    group("rockers", [
      rocker("音量", take("volume-down", "volume-up")),
      rocker("チャンネル", take("channel-down", "channel-up")),
    ].filter(Boolean)),
    group("pad", take("up", "left", "ok", "right", "down")),
    group("grid", [...left].map(make)),
  ].filter(Boolean);
}

// ---- LAN の機器の登録 ----

let pairing; // コードの入力を待っている登録

async function loadConnections() {
  try {
    const list = await api("api/connections");
    $("connection-list").replaceChildren(...list.map((c) => el("li", {},
      el("span", {}, `${c.name}(${c.host})`),
      c.adb === undefined ? null : el("button", {
        type: "button", "aria-label": `${c.name} の ADB を${c.adb ? "切る" : "つなぐ"}`, onclick: (e) => setADB(c, e.target),
      }, c.adb ? "ADB を切る" : "ADB をつなぐ"),
      el("button", { type: "button", "aria-label": `${c.name} の登録を削除`, onclick: () => removeConnection(c) }, "削除"))));
  } catch (err) {
    toast(err.message, true);
  }
}

async function setADB(c, button) {
  button.disabled = true;
  if (!c.adb) toast("テレビの画面に表示が出たら、「このパソコンからの USB デバッグを常に許可する」を選んで許可してください", true);
  try {
    await api("api/connections/adb", { id: c.id, on: !c.adb });
    toast(`${c.name}: ADB を${c.adb ? "切りました" : "つなぎました"}`);
  } catch (err) {
    toast(err.message, true);
  }
  loadConnections();
  load(true);
}

async function removeConnection(c) {
  if (!confirm(`${c.name} の登録を削除しますか?`)) return;
  try {
    await api("api/connections/remove", { id: c.id });
  } catch (err) {
    toast(err.message, true);
  }
  loadConnections();
  load();
}

function showPairing(id) {
  pairing = id;
  $("add").hidden = Boolean(id);
  $("pair").hidden = !id;
  if (id) $("pair").elements.code.focus();
}

// submit は、送信中のボタンを無効にして request を呼ぶ。成功したら true を返す。
async function submit(form, request) {
  const button = form.querySelector("button");
  button.disabled = true;
  try {
    await request(Object.fromEntries(new FormData(form)));
    return true;
  } catch (err) {
    toast(err.message, true);
    return false;
  } finally {
    button.disabled = false;
  }
}

function connected() {
  $("add").reset();
  $("pair").reset();
  showPairing();
  toast("登録しました");
  loadConnections();
  load();
}

$("add").addEventListener("submit", async (e) => {
  e.preventDefault();
  let id;
  if (!await submit(e.target, async (fields) => { id = (await api("api/connections", fields)).pairing; })) return;
  if (id) showPairing(id);
  else connected();
});
$("pair").addEventListener("submit", async (e) => {
  e.preventDefault();
  if (await submit(e.target, ({ code }) => api("api/connections/pair", { pairing, code }))) connected();
  else {
    // コードは1回しか使えないので、最初からやり直す。
    e.target.reset();
    showPairing();
  }
});
$("connections").addEventListener("toggle", (e) => e.target.open && loadConnections());

$("refresh").addEventListener("click", () => load(true));
document.addEventListener("visibilitychange", () => document.hidden || load());
setInterval(() => document.hidden || load(), POLL_MS);
load();
