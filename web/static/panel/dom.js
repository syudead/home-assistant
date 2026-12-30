// 画面の部品

export const $ = (id) => document.getElementById(id);

export function el(tag, props = {}, ...children) {
  const node = document.createElement(tag);
  for (const [key, value] of Object.entries(props)) {
    if (value === undefined || value === false) continue;
    if (key.startsWith("on")) node.addEventListener(key.slice(2), value);
    else node.setAttribute(key, value === true ? "" : value);
  }
  node.append(...children.flat().filter((c) => c != null && c !== false));
  return node;
}

const PATHS = {
  mic: "M12 3a3 3 0 0 1 3 3v6a3 3 0 0 1-6 0V6a3 3 0 0 1 3-3zM5 11a7 7 0 0 0 14 0M12 18v3",
  "mic-off": "M12 3a3 3 0 0 1 3 3v6a3 3 0 0 1-6 0V6a3 3 0 0 1 3-3zM5 11a7 7 0 0 0 14 0M12 18v3M4 4l16 16",
  settings: "M4 7h9M19 7h1M4 17h1M11 17h9M16 4.5v5M8 14.5v5",
  minus: "M5 12h14", plus: "M5 12h14M12 5v14", back: "M15 5l-7 7 7 7",
  up: "M6 15l6-6 6 6", down: "M6 9l6 6 6-6", left: "M15 6l-6 6 6 6", right: "M9 6l6 6-6 6",
};

export function icon(name) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  const path = document.createElementNS(svg.namespaceURI, "path");
  path.setAttribute("d", PATHS[name]);
  svg.append(path);
  return svg;
}

export const button = (label, onclick, props = {}, ...content) =>
  el("button", { type: "button", "data-key": label, onclick, ...props }, ...(content.length ? content : [label]));

export const iconButton = (name, label, onclick, props) => button(label, onclick, { "aria-label": label, ...props }, icon(name));

export const toggle = (label, on, change) => el("button", {
  type: "button", role: "switch", class: "switch", "aria-label": label, "aria-checked": String(on), "data-key": `switch-${label}`,
  onclick: () => change(!on),
}, el("i"));

export const segments = (label, options, current, pick) => el("div", { class: "segments", role: "group", "aria-label": label },
  options.map((o) => button(o.name, () => pick(o), { "aria-pressed": String(o.id === current), "data-key": `${label}-${o.id}` })));

export const row = (name, ...end) => el("div", { class: "row" }, typeof name === "string" ? el("span", {}, name) : name, ...end);

// 描き直しても、選んでいる部品と一覧の位置を保つ
export function replace(parent, ...children) {
  const key = parent.contains(document.activeElement) ? document.activeElement.dataset.key : undefined;
  const top = parent.scrollTop;
  parent.replaceChildren(...children.flat().filter(Boolean));
  parent.scrollTop = top;
  if (key) parent.querySelector(`[data-key="${CSS.escape(key)}"]`)?.focus({ preventScroll: true });
}

let timer;
export function toast(text) {
  $("toast").textContent = text;
  $("toast").classList.add("show");
  clearTimeout(timer);
  timer = setTimeout(() => $("toast").classList.remove("show"), 6000);
}
