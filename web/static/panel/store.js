// 家電の状態と操作。画面には触れないので、ほかの画面やネイティブの殻からもそのまま使える。

const POLL_MS = 60_000;
// 続けて押したとき、最後の値だけを1回で送るための待ち時間
const DELAY_MS = { climate: 800, brightness: 400, volume: 400 };

async function api(path, body) {
  let res;
  try {
    res = await fetch(`/api/${path}`, body && {
      method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
    });
  } catch {
    throw new Error("サーバーにつながりません");
  }
  const data = await res.json();
  if (!res.ok) throw new Error(data.error);
  return data;
}

export const isKnown = (d) => d.certainty !== "unknown";
export const isRunning = (d) => !d.power || (isKnown(d) && d.power.on);

export class Store extends EventTarget {
  devices = [];
  error = "";
  #drafts = new Map(); // `${id} ${項目}` → { value, timer, sending }
  #loading = false;

  start() {
    this.load();
    setInterval(() => document.hidden || this.load(), POLL_MS);
    document.addEventListener("visibilitychange", () => document.hidden || this.load());
  }

  async load() {
    if (this.#loading) return;
    this.#loading = true;
    try {
      const state = await api("state");
      this.devices = state.devices ?? [];
      this.error = (state.errors ?? []).join(" ");
    } catch (err) {
      this.error = err.message;
    }
    this.#loading = false;
    this.#changed();
  }

  recordings = async (id) => (await api(`recordings?id=${encodeURIComponent(id)}`)).entries ?? [];

  get(id) { return this.devices.find((d) => d.id === id); }

  // 送る前や送っている間の値。なければ undefined
  draft(id, key) { return this.#drafts.get(`${id} ${key}`)?.value; }

  // すぐに1回だけ送る。失敗しても再送しない
  async send(id, command) {
    try {
      const next = await api("send", { id, ...command });
      this.devices = this.devices.map((d) => (d.id === id ? next : d));
      return true;
    } catch (err) {
      this.dispatchEvent(new CustomEvent("failed", { detail: `${this.get(id)?.name ?? "機器"}: ${err.message}` }));
      return false;
    } finally {
      this.#changed();
    }
  }

  // 続けて変える値(climate, brightness, volume)。最後の値だけを送る
  set(id, key, value) {
    const k = `${id} ${key}`;
    const p = this.#drafts.get(k) ?? {};
    this.#drafts.set(k, p);
    p.value = value;
    clearTimeout(p.timer);
    // 停止中に温度などを送ると電源が入る機器があるため、運転を始めるときに一緒に送る
    if (key !== "climate" || isRunning(this.get(id))) p.timer = setTimeout(() => this.#flush(id, key), DELAY_MS[key]);
    this.#changed();
  }

  // 選べる温度や風量はモードごとに違うので、モードを変えたら他の変更は捨てる
  climate(id, patch) {
    this.set(id, "climate", patch.mode ? patch : { ...this.draft(id, "climate"), ...patch });
  }

  async power(id, on) {
    const k = `${id} climate`;
    const p = this.#drafts.get(k);
    clearTimeout(p?.timer);
    if (p?.sending) await p.sending;
    const climate = on ? p?.value : undefined;
    this.#drafts.delete(k);
    return this.send(id, climate ? { power: on, climate } : { power: on });
  }

  async #flush(id, key) {
    const k = `${id} ${key}`;
    const p = this.#drafts.get(k);
    if (!p || p.sending) return; // 終わったときに、最後の値を送る
    if (!this.get(id) || (key === "climate" && !isRunning(this.get(id)))) return;
    const value = p.value;
    p.sending = this.send(id, { [key]: value });
    const ok = await p.sending;
    p.sending = undefined;
    if (this.#drafts.get(k) !== p) return;
    if (ok && p.value !== value) this.set(id, key, p.value);
    else this.#drafts.delete(k); // 失敗したら、動かした値を元に戻す
    this.#changed();
  }

  #changed() { this.dispatchEvent(new Event("change")); }
}
