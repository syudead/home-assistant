// 家電の操作画面。機器の種類は決め打ちせず、できることから、どの列に出すかを決める。
import { $, el, icon, button, iconButton, toggle, segments, row, replace, toast } from "./dom.js";
import { isKnown, isRunning } from "./store.js";

const RECORDINGS_MS = 30 * 60_000;
// 機器のボタンやアプリの名前のうち、テレビの映すものとして上に並べるもの
const SOURCES = ["地デジ", "BS", "CS", "YouTube", "Netflix", "Prime Video"];
const QUICK_LIGHTS = ["全灯", "常夜灯"];
const ARROWS = { up: "up", down: "down", left: "left", right: "right", "volume-up": "plus", "volume-down": "minus", "channel-up": "up", "channel-down": "down" };

const role = (d, name) => d.buttons?.find((b) => b.role === name);
const named = (d, name) => d.buttons?.find((b) => b.name === name);
const isSensor = (d) => Boolean(d.measurements) && !(d.power || d.climate || d.brightness || d.buttons);
const isTV = (d) => Boolean(d.volume || d.channels || d.opensURL || role(d, "volume-up"));
const isLight = (d) => Boolean(d.brightness || d.buttons?.some((b) => b.id.startsWith("light:"))) || (/照明|ライト|ランプ|電気/.test(d.name) && Boolean(d.power || d.buttons));

export function startHome(store) {
  let recordings = [];
  let recordingsAt = 0;
  let sheetFor; // 詳しい操作を開いている機器
  let dragging = false;

  // ---- どの機器を大きく出すか ----

  const chosen = (slot) => { try { return localStorage.getItem(`main-${slot}`); } catch { return null; } };
  const choose = (slot, id) => { try { localStorage.setItem(`main-${slot}`, id); } catch { /* 覚えられなくても操作はできる */ } render(); };

  function assign() {
    const usable = store.devices.filter((d) => !isSensor(d));
    const slots = { climate: usable.filter((d) => d.climate), light: usable.filter((d) => !d.climate && !isTV(d) && isLight(d)), tv: usable.filter((d) => !d.climate && isTV(d)) };
    // 同じテレビが赤外線と LAN の両方にあれば、状態の分かるほうを使う
    slots.tv.sort((a, b) => (b.certainty === "confirmed") - (a.certainty === "confirmed"));
    const main = {};
    for (const [slot, list] of Object.entries(slots)) main[slot] = list.find((d) => d.id === chosen(slot)) ?? list[0];
    const shown = new Set(Object.values(main).map((d) => d?.id));
    const rest = usable.filter((d) => !shown.has(d.id));
    return { main, slots, rest, recorder: usable.find((d) => d.hasLibrary) };
  }

  // ---- 部品 ----

  const press = (d, b, props = {}, symbols = true) => {
    const name = symbols && ARROWS[b.role];
    const node = button(b.name, async () => {
      node.disabled = true; // 二重に押さない
      await store.send(d.id, { button: b.id });
      node.disabled = false;
    }, { "aria-label": name ? b.name : undefined, "data-key": `${d.id}-${b.id}`, ...props }, name ? icon(name) : b.name);
    return node;
  };

  const powerSwitch = (d) => (d.power ? toggle(d.name, isKnown(d) && d.power.on, (on) => store.power(d.id, on)) : null);
  const title = (d) => el("div", { class: "title" }, el("h2", {}, button(d.name, () => openSheet(d.id), { class: "plain" })), powerSwitch(d));

  function climateParts(d) {
    const view = { ...d.climate, ...store.draft(d.id, "climate") };
    const mode = d.climate.modes.find((m) => m.id === view.mode) ?? {};
    const temps = mode.temps ?? [];
    const at = temps.indexOf(view.temp);
    const step = (delta, name, label) => {
      // 範囲外や不明のときは、どちらを押しても選べる値の中央から始める
      const next = at < 0 ? temps[Math.floor(temps.length / 2)] : temps[at + delta];
      return iconButton(name, label, () => store.climate(d.id, { temp: next }), { disabled: next === undefined });
    };
    const text = at < 0 ? "--" : mode.tempRelative && view.temp > 0 ? `+${view.temp}` : String(view.temp);
    const picks = [["fan", "風量", mode.fans], ["dirV", "上下の風向", mode.dirsV], ["dirH", "左右の風向", mode.dirsH]]
      .filter(([, , options]) => (options ?? []).length > 1)
      .map(([key, label, options]) => row(label, el("select", {
        "aria-label": label, "data-key": key, onchange: (e) => store.climate(d.id, { [key]: e.target.value }),
      }, options.some((o) => o.id === view[key]) ? null : el("option", { value: "", disabled: true, selected: true }, "--"),
      options.map((o) => el("option", { value: o.id, selected: o.id === view[key] }, o.name)))));
    return {
      temp: temps.length ? el("div", { class: "temp" }, step(-1, "minus", "温度を下げる"),
        el("output", { class: text.length > 3 ? "long" : undefined }, text), step(1, "plus", "温度を上げる")) : el("div", { class: "temp" }),
      modes: d.climate.modes.length > 1 ? segments("運転", d.climate.modes, view.mode, (m) => m.id !== view.mode && store.climate(d.id, { mode: m.id })) : null,
      picks,
    };
  }

  function dimmer(d) {
    const known = isKnown(d);
    const on = !d.power || d.power.on;
    const value = store.draft(d.id, "brightness") ?? (known && on ? d.brightness.percent : 0);
    const fill = el("i");
    const text = el("span", { class: "sub" });
    const show = (v) => { fill.style.height = `${v}%`; text.textContent = v ? `${v}%` : known ? "オフ" : "--"; bar.setAttribute("aria-valuenow", v); };
    const bar = el("div", { class: "bar", role: "slider", tabindex: "0", "aria-label": "明るさ", "aria-valuemin": "1", "aria-valuemax": "100", "data-key": "brightness" }, fill);
    const at = (e) => { const r = bar.getBoundingClientRect(); return Math.min(100, Math.max(1, Math.round((r.bottom - e.clientY) / r.height * 100))); };
    bar.addEventListener("pointerdown", (e) => { dragging = true; bar.setPointerCapture(e.pointerId); show(at(e)); });
    bar.addEventListener("pointermove", (e) => bar.hasPointerCapture(e.pointerId) && show(at(e)));
    bar.addEventListener("pointerup", (e) => { dragging = false; store.set(d.id, "brightness", at(e)); });
    bar.addEventListener("pointercancel", () => { dragging = false; render(); });
    bar.addEventListener("keydown", (e) => {
      const delta = { ArrowUp: 5, ArrowRight: 5, ArrowDown: -5, ArrowLeft: -5 }[e.key];
      if (delta) { e.preventDefault(); store.set(d.id, "brightness", Math.min(100, Math.max(1, value + delta))); }
    });
    show(value);
    return el("div", { class: "dimmer" }, bar, text);
  }

  const pad = (d) => {
    const cell = (b) => (b ? press(d, b) : el("span"));
    const ok = role(d, "ok");
    if (!ok) return null;
    return el("div", { class: "pad" }, el("span"), cell(role(d, "up")), el("span"),
      cell(role(d, "left")), cell(ok), cell(role(d, "right")),
      cell(named(d, "戻る")), cell(role(d, "down")), cell(named(d, "ホーム")));
  };

  function volume(d) {
    const up = role(d, "volume-up"), down = role(d, "volume-down");
    if (!d.volume) return up && down ? el("div", { class: "rocker" }, press(d, up), el("span", {}, "音量"), press(d, down)) : null;
    const level = store.draft(d.id, "volume") ?? d.volume.level;
    const step = (delta, name, label) => iconButton(name, label,
      () => store.set(d.id, "volume", Math.min(d.volume.max, Math.max(0, level + delta))));
    return el("div", { class: "rocker" }, step(1, "plus", "音量を上げる"), el("span", {}, d.volume.muted ? "消音中" : `音量 ${level}`), step(-1, "minus", "音量を下げる"));
  }

  function channels(d) {
    const up = role(d, "channel-up"), down = role(d, "channel-down");
    return up && down ? el("div", { class: "rocker" }, press(d, up), el("span", {}, "チャンネル"), press(d, down)) : null;
  }

  function watching(d) {
    if (d.power && isKnown(d) && !d.power.on) return "オフ";
    const c = d.currentChannel;
    if (c) return c.program || c.name;
    return d.app?.name ?? d.input?.name ?? "";
  }

  function sources(d) {
    const found = SOURCES.flatMap((name) => named(d, name) ?? []).slice(0, 4);
    if (found.length < 2) return null;
    const now = d.currentChannel ? "地デジ" : d.app?.name ?? d.input?.name;
    return segments("映すもの", found, found.find((b) => b.name === now)?.id, (b) => store.send(d.id, { button: b.id }));
  }

  const duration = (r) => {
    if (!r.seconds) return "";
    const minutes = Math.max(1, Math.round((r.seconds - (r.resumeSeconds ?? 0)) / 60));
    return r.resumeSeconds ? `残り${minutes}分` : `${minutes}分`;
  };

  const recordingRow = (d, r) => row(button(r.title, () => store.send(d.id, { recording: r.id, ...(r.resumeSeconds ? { position: r.resumeSeconds } : {}) }),
    { class: "plain", "data-key": r.id }), el("span", { class: "sub" }, duration(r)));

  // ---- 3つの列 ----

  function render() {
    if (dragging) return;
    const { main, slots, rest, recorder } = assign();
    renderHeader();

    const others = rest.map((d) => row(button(d.name, () => openSheet(d.id), { class: "plain" }), powerSwitch(d)));
    if (main.climate) {
      const d = main.climate, parts = climateParts(d);
      $("climate").classList.toggle("stopped", !isRunning(d));
      replace($("climate"), title(d), parts.temp, parts.modes, el("div", { class: "rows" }, parts.picks, others));
    } else {
      $("climate").classList.remove("stopped");
      replace($("climate"), el("div", { class: "rows" }, others));
    }

    if (main.light) {
      const d = main.light;
      const all = (d.buttons ?? []).filter((b) => b.role !== "power" || !d.power);
      const often = all.filter((b) => QUICK_LIGHTS.includes(b.name));
      const quick = d.brightness ? (often.length ? often : all).slice(0, 2) : all.slice(0, 8);
      replace($("light"), title(d), d.brightness ? dimmer(d) : null,
        el("div", { class: d.brightness ? "stack" : "stack tall" }, quick.map((b) => press(d, b))));
    } else replace($("light"));

    if (main.tv) {
      const d = main.tv;
      const power = !d.power && role(d, "power");
      replace($("tv"), el("div", { class: "title" }, title(d).firstChild, powerSwitch(d) ?? (power ? press(d, power) : null)),
        el("div", { class: "watching" }, watching(d)), sources(d),
        el("div", { class: "remote" }, pad(d), channels(d), volume(d)),
        recorder && el("div", {}, recordings.map((r) => recordingRow(recorder, r))));
    } else replace($("tv"));

    if (sheetFor) renderSheet();
    if (recorder && !document.hidden && Date.now() - recordingsAt > RECORDINGS_MS) loadRecordings(recorder);
    sheetSlots = slots;
  }
  let sheetSlots = {};

  async function loadRecordings(d) {
    recordingsAt = Date.now();
    try {
      recordings = (await store.recordings(d.id)).filter((r) => !r.folder).slice(0, 3);
      render();
    } catch { /* 一覧が取れなくても、ほかの操作には影響しない。次の回で取り直す */ }
  }

  function renderHeader() {
    const now = new Date();
    $("clock").textContent = $("big-clock").textContent = `${now.getHours()}:${String(now.getMinutes()).padStart(2, "0")}`;
    const sensor = store.devices.find((d) => d.measurements?.some((m) => m.name === "温度" && m.value !== null));
    const read = (name) => { const m = sensor?.measurements.find((x) => x.name === name); return m && m.value !== null ? `${m.value}${m.unit}` : ""; };
    $("room").textContent = sensor ? [sensor.name, read("温度"), read("湿度")].filter(Boolean).join(" ") : "";
    $("big-room").textContent = [read("温度"), read("湿度")].filter(Boolean).join("  ");
    $("error").textContent = store.error;
    $("error").hidden = !store.error;
  }

  // ---- 1台の、すべての操作 ----

  function openSheet(id) {
    sheetFor = id;
    renderSheet();
    if (!$("sheet").open) $("sheet").showModal();
  }

  function renderSheet() {
    const d = store.get(sheetFor);
    if (!d) return $("sheet").close();
    const slot = Object.keys(sheetSlots).find((s) => sheetSlots[s].length > 1 && sheetSlots[s].some((x) => x.id === d.id));
    const isMain = slot && assign().main[slot].id === d.id;
    const parts = [el("div", { class: "title" }, el("h2", {}, d.name), powerSwitch(d) ?? el("span"), button("閉じる", () => $("sheet").close()))];
    if (d.climate) { const c = climateParts(d); parts.push(c.temp, c.modes, ...c.picks); }
    if (d.brightness) parts.push(row("明るさ", el("input", { type: "range", min: "1", max: "100", value: String(d.brightness.percent), "data-key": "sheet-brightness", onchange: (e) => store.set(d.id, "brightness", Number(e.target.value)) })));
    if (d.channels) {
      parts.push(row("放送", el("select", { "aria-label": "放送", "data-key": "channel", onchange: (e) => store.send(d.id, { channel: e.target.value }) },
        el("option", { value: "", disabled: true, selected: true }, d.currentChannel?.name ?? "選ぶ"),
        d.channels.map((c) => el("option", { value: c.id }, c.name)))));
    }
    if (d.apps) {
      parts.push(row("アプリ", el("select", { "aria-label": "アプリ", "data-key": "app", onchange: (e) => store.send(d.id, { app: e.target.value }) },
        el("option", { value: "", disabled: true, selected: true }, d.app?.name ?? "選ぶ"),
        d.apps.map((c) => el("option", { value: c.id }, c.name)))));
    }
    const groups = Map.groupBy ? Map.groupBy(d.buttons ?? [], (b) => b.group ?? "") : new Map([["", d.buttons ?? []]]);
    for (const [name, list] of groups) {
      if (name) parts.push(el("div", { class: "group" }, name));
      else if (parts.length > 1) parts.push(el("div", { class: "group" }));
      parts.push(el("div", { class: "grid" }, list.map((b) => press(d, b, {}, false))));
    }
    if (slot && !isMain) parts.push(el("div", { class: "group" }), button("ホームに大きく出す", () => { choose(slot, d.id); $("sheet").close(); }));
    replace($("sheet"), parts);
  }
  $("sheet").addEventListener("close", () => { sheetFor = undefined; });
  $("sheet").addEventListener("click", (e) => e.target === $("sheet") && $("sheet").close());

  store.addEventListener("change", render);
  store.addEventListener("failed", (e) => toast(e.detail));
  setInterval(renderHeader, 5000);
  render();
}
