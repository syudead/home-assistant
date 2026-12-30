// しばらく触らなければ、暗い時計だけにする。iPad が自分で画面を消さないようにもする。
import { $ } from "./dom.js";

const IDLE_MS = 3 * 60_000;

export function startStandby() {
  let timer;
  let busy = false;
  const sleep = () => {
    if (busy || $("sheet").open || !$("voices").hidden) return arm();
    $("standby").hidden = false;
  };
  const arm = () => { clearTimeout(timer); timer = setTimeout(sleep, IDLE_MS); };
  const wake = () => { $("standby").hidden = true; arm(); };

  // 時計を消すために触った1回で、下の家電を動かさない
  for (const type of ["pointerdown", "pointerup", "click"]) {
    addEventListener(type, (e) => {
      if (!$("standby").hidden && $("standby").contains(e.target)) {
        e.preventDefault();
        e.stopPropagation();
        if (type === "click") wake();
      } else arm();
    }, true);
  }
  addEventListener("keydown", wake);
  // 同じ所を光らせ続けない
  setInterval(() => {
    $("standby").firstElementChild.style.transform = `translate(${Math.random() * 120 - 60}px, ${Math.random() * 120 - 60}px)`;
  }, 60_000);
  arm();
  keepAwake();
  return { wake, busy: (on) => { busy = on; if (on) wake(); } };
}

// 使えない版でも、ほかの機能は動く
function keepAwake() {
  let lock;
  const request = async () => {
    if (!navigator.wakeLock || document.hidden || (lock && !lock.released)) return;
    try { lock = await navigator.wakeLock.request("screen"); } catch { /* 次に触ったときに取り直す */ }
  };
  request();
  document.addEventListener("visibilitychange", request);
  addEventListener("pointerup", request);
}
