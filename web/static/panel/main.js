import { $, icon, toast } from "./dom.js";
import { Store } from "./store.js";
import { startHome } from "./home.js";
import { startStandby } from "./standby.js";

const store = new Store();
$("settings").append(icon("settings"));
startHome(store);
const standby = startStandby();
store.start();

// 声の機能は別に読み込む。読み込めなくても、動かなくなっても、家電の操作には影響しない。
import("./voice-ui.js")
  .then((voice) => voice.startVoice({ store, standby }))
  .catch((err) => {
    console.error(err);
    $("settings").onclick = () => toast("声の機能を読み込めません");
  });
