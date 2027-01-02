"""SenseCAP Watcher への書き込みを、模擬の端末で試す。

- 書き込みの部分は、ESP32-S3 の ROM が動く QEMU を相手にする。FIRMWARE と QEMU があるときだけ動く。
- トークンと待ち受けの部分は、擬似端末の先の模擬の Watcher を相手にする。
"""
import hashlib
import io
import json
import os
import random
import shutil
import subprocess
import sys
import threading
import time
import zipfile
from pathlib import Path
from types import SimpleNamespace

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "watcher"))
import flash  # noqa: E402

TOKEN = "mgst_" + "A" * 43


def port(device, location, vid=0x1A86, pid=0x55D2):
    return SimpleNamespace(device=device, location=location, vid=vid, pid=pid)


def test_the_second_port_is_the_watcher(monkeypatch):
    ports = [port("COM9", "1-4:x.0"), port("COM3", "1-4:x.2"), port("COM1", "1-2", 0x303A, 0x1001)]
    monkeypatch.setattr(flash.list_ports, "comports", lambda: ports)
    assert flash.find_port() == "COM3"
    ports += [port("COM5", "1-6:x.0"), port("COM6", "1-6:x.2")]
    with pytest.raises(flash.Failed, match="1つに決められません"):
        flash.find_port()
    ports[:] = []
    with pytest.raises(flash.Failed, match="見つかりません"):
        flash.find_port()


@pytest.mark.skipif(os.name == "nt", reason="擬似端末がない")
def test_the_token_and_the_wake_word_go_over_the_console(monkeypatch, capfd):
    import pty
    import tty

    ours, theirs = pty.openpty()
    tty.setraw(ours)
    tty.setraw(theirs)
    seen = []

    def watcher():
        text = b""
        while True:
            try:
                text += os.read(ours, 4096)
            except OSError:
                return
            *lines, text = text.split(b"\n")
            for line in filter(None, lines):
                seen.append(line.decode())
                if len(seen) == 1:
                    continue                    # 起動中で聞き逃した
                if line == b">wake.on":
                    os.write(ours, b'I (1) x\r\n@wake {"enabled":true,"listening":true}\r\n')
                elif line == b">sdk_token=" + TOKEN.encode():
                    os.write(ours, b"@sdk_token ok\r\n")
                elif line == b">status":
                    state = b'true,"state":"Online"' if seen.count(">status") > 1 else b'false,"state":"Unpaired"'
                    os.write(ours, b'@status {"device":{"link":{"paired":' + state + b'}}}\r\n')
                else:
                    os.write(ours, b"@sdk_token error invalid\r\n")

    threading.Thread(target=watcher, daemon=True).start()
    device = os.ttyname(theirs)
    flash.say(device, "sdk_token=" + TOKEN, r"@sdk_token ok", r"@sdk_token error \S+", 10)
    flash.say(device, "status", r'"link":\{"paired":true,"state":"Online"', seconds=10)
    assert seen.count(">status") == 2
    flash.say(device, "wake.on", r'@wake \{"enabled":true', None, 10)
    with pytest.raises(flash.Failed, match="拒否"):
        flash.say(device, "sdk_token=x", r"@sdk_token ok", r"@sdk_token error \S+", 10)
    assert seen[:2] == [">sdk_token=" + TOKEN] * 2
    assert TOKEN not in "".join(capfd.readouterr())


SOCKET = 5555


@pytest.fixture
def unit(tmp_path):
    """工場出荷時のデータが入った、書き込みモードの ESP32-S3。"""
    if not shutil.which("qemu-system-xtensa") or not os.environ.get("FIRMWARE"):
        pytest.skip("QEMU か FIRMWARE がない")
    chip = tmp_path / "flash.bin"
    chip.write_bytes(random.Random(1).randbytes(16 << 20))  # QEMU は 16 MB まで。書き込む範囲はその中に収まる
    log = open(tmp_path / "qemu.log", "wb")
    machine = subprocess.Popen(
        ["qemu-system-xtensa", "-nographic", "-machine", "esp32s3", "-m", "8M",
         "-drive", f"file={chip},if=mtd,format=raw", "-global", "driver=esp32s3.gpio,property=strap_mode,value=0x07",
         "-serial", f"tcp:127.0.0.1:{SOCKET},server,nowait"], stdin=subprocess.DEVNULL, stdout=log, stderr=log)
    time.sleep(2)
    assert machine.poll() is None, (tmp_path / "qemu.log").read_text()
    yield chip
    machine.kill()
    machine.wait()


def test_backup_then_write_then_restore(unit, tmp_path, monkeypatch):
    firmware, backup, url = os.environ["FIRMWARE"], tmp_path / "backup", f"socket://127.0.0.1:{SOCKET}"
    backup.mkdir()
    before = unit.read_bytes()
    factory = before[flash.FACTORY:flash.FACTORY + flash.FACTORY_SIZE]
    said = []
    monkeypatch.setattr(flash, "restart", lambda port: None)     # 模擬の端末は、書き込みモードのままにする
    monkeypatch.setattr(flash, "say", lambda port, line, *a, **k: said.append(line))
    monkeypatch.setattr(sys, "stdin", io.StringIO(TOKEN + "\n"))
    flash.install(firmware, backup, url)

    (saved,) = backup.iterdir()
    assert saved.read_bytes() == factory
    after = unit.read_bytes()
    with zipfile.ZipFile(firmware) as z:
        for offset, name in json.loads(z.read("parts.json")):
            data, at = z.read(name), int(offset, 16)
            assert hashlib.sha256(after[at:at + len(data)]).digest() == hashlib.sha256(data).digest(), name
    assert said == ["sdk_token=" + TOKEN, "status", "wake.on"]    # 登録が済んでから待ち受けを始める
    assert set(after[flash.NVS:flash.NVS + flash.NVS_SIZE]) == {0xFF}

    # 2回目は更新。退避したものを上書きせず、端末の設定も消さない
    assert flash.save_factory_data(url, backup) is False
    assert saved.read_bytes() == factory
    # 退避したものがなければ、Muse のデータを工場出荷時のものと取り違えない
    other = tmp_path / "other"
    other.mkdir()
    assert flash.save_factory_data(url, other) is False
    assert not list(other.iterdir())

    flash.restore(backup, url)
    assert unit.read_bytes()[flash.FACTORY:flash.FACTORY + flash.FACTORY_SIZE] == factory


@pytest.mark.skipif(not shutil.which("gcc"), reason="gcc がない")
def test_when_the_unit_updates_itself(tmp_path):
    release = (Path(flash.__file__).parent / "release.txt").read_text()
    number = int(release.split()[0].removeprefix("watcher-"))
    (tmp_path / "t.c").write_text(r"""
#include <assert.h>
#include "update_plan.h"
int main(int argc, char **argv) {
    long n;
    assert(argc == 3 && update_published(argv[1]) == atol(argv[2]));
    assert(update_published("watcher-12 ab\n") == 12);
    assert(!update_published("") && !update_published("404: Not Found") && !update_published("watcher-x a")
           && !update_published("watcher-2") && !update_published("watcher--2 a"));
    assert(update_wanted(3, "2.0.0", "", &n) && n == 1);
    assert(!update_wanted(2, "2.0.0", "", &n) && !update_wanted(1, "2.0.0", "", &n));
    assert(update_wanted(3, "2.0.0", "3:2", &n) && n == 3);
    assert(!update_wanted(3, "2.0.0", "3:3", &n));       /* 3回だめなら、次の版を待つ */
    assert(update_wanted(4, "2.0.0", "3:3", &n) && n == 1);
    assert(update_wait_s(100) == 86400);
    assert(update_http_time("Wed, 30 Dec 2026 17:00:44 GMT") == 1798650044 && update_http_time("Tue, 29 Feb 2028 00:00:00 GMT") == 1835395200);
    assert(!update_http_time("") && !update_http_time("Wed, 30 Foo 2026 17:00:44 GMT"));
    int64_t four = 1798570800;                           /* 2026-12-29 19:00 UTC */
    assert(four % 86400 == 19 * 3600);
    assert(update_wait_s(four) == 86400 && update_wait_s(four - 7200) == 7200 && update_wait_s(four + 60) == 86340);
    assert(update_wait_s(four - 60) == 86460);           /* 少し早く起きても、続けて2回は見に行かない */
}
""")
    program = tmp_path / "t"
    subprocess.run(["gcc", "-Wall", "-Wextra", "-Werror", "-fsanitize=address,undefined", "-I", Path(flash.__file__).parent,
                    tmp_path / "t.c", "-o", program], check=True)
    subprocess.run([program, release, str(number)], check=True)


def test_quiet_wake(tmp_path):
    """検出器が反応したときに、部屋の音の大きさと、声がどれだけ大きいかを測る"""
    (tmp_path / "t.c").write_text(r"""
#include <assert.h>
#include "quiet_wake.h"
int main(void) {
    quiet_wake_t q = {0};
    int fired = 0;
    for (int i = 0; i < 450; i++) {
        quiet_wake_score(&q, i == 268 ? .6f : .01f);
        bool heard = i == 272 || i == 280;              /* 2回目は2秒以内なので数えない */
        if (quiet_wake_step(&q, i >= 250 && i < 272 ? -42 : -56 + i % 5, heard)) { fired++; assert(i == 272); }
    }
    assert(fired == 1);
    assert(q.top > .59f && q.rise > 9 && q.rise < 14 && q.room > -57 && q.room < -51);
    quiet_wake_reset(&q);
    assert(quiet_wake_step(&q, -40, true) && q.rise == 0);      /* 聞き始めて4秒たたないうちは、比べる相手がない */
    return 0;
}
""")
    program = tmp_path / "t"
    subprocess.run(["gcc", "-Wall", "-Wextra", "-Werror", "-fsanitize=address,undefined", "-I", Path(flash.__file__).parent,
                    tmp_path / "t.c", "-o", program, "-lm"], check=True)
    subprocess.run([program], check=True)


def test_own_wake(tmp_path):
    """配る重みが検出器の形に合っていて、静かな音では反応しない。大きさの違う重みは断る"""
    (tmp_path / "t.c").write_text(r"""
#include <assert.h>
#include <stdio.h>
#include "own_wake.h"
int main(int argc, char **argv) {
    static _Alignas(16) uint8_t w[400000];
    static own_wake_t o;
    FILE *f = fopen(argv[argc - 1], "rb");
    size_t n = fread(w, 1, sizeof w, f);
    fclose(f);
    assert(!detector_init(&o.detector, w, n - 1) && !detector_init(&o.detector, w + 1, n));
    assert(detector_init(&o.detector, w, n));
    own_wake_reset(&o);
    int8_t x[3][40];
    float score;
    for (int i = 0; i < 2000; i++) {
        for (int k = 0; k < 120; k++) ((int8_t *)x)[k] = (int8_t)(-128 + (i * 7 + k * 13) % 12);
        assert(!own_wake_step(&o, (const int8_t (*)[40])x, .01f, &score) && score >= 0 && score < .2f);
    }
    return 0;
}
""")
    program, here = tmp_path / "t", Path(flash.__file__).parent
    subprocess.run(["gcc", "-Wall", "-Wextra", "-Werror", "-O2", "-fsanitize=address,undefined", "-I", here, "-I", here.parent / "wakeword",
                    tmp_path / "t.c", "-o", program, "-lm"], check=True)
    subprocess.run([program, here.parent / "wakeword/models/own_wake.bin"], check=True)
    # 端末では C++ から使う
    (tmp_path / "t.cpp").write_text('#include "own_wake.h"\nbool step(own_wake_t *o, const int8_t x[3][40], float *s) { return own_wake_step(o, x, 0.1f, s); }\n')
    subprocess.run(["g++", "-std=gnu++17", "-Wall", "-Wextra", "-Werror", "-I", here, "-I", here.parent / "wakeword", "-c", tmp_path / "t.cpp",
                    "-o", tmp_path / "t.o"], check=True)


def test_one_turn(tmp_path):
    """1つの用件で通話が終わる。テレビの音が続いていても、終わらないことはない"""
    (tmp_path / "t.c").write_text(r"""
#include <assert.h>
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include "one_turn.h"
#define S ONE_TURN_S
typedef struct { double say, answer, answer_end, live, work_end; float me, tv; const char *said; double heard, sound_end, done; const char *text; float caller, room, tail; } scene_t;
static double shut, cut;
static bool held;       /* 最後まで何も送らなかった */
/* 0秒に呼んだあとの部屋。声とテレビは、音節ごとに大きさが揺れる */
static const char *play(scene_t s) {
    one_turn_t t;
    one_turn_start(&t, 0, s.caller ? s.caller : -20, s.room ? s.room : -100);
    held = true;
    if (s.tail) t.woke_at = 0;
    shut = cut = -1;
    bool heard = false;
    for (int i = 0; i < 200 * 50; i++) {
        double at = i / 50.0;
        if (s.tail && at < 0.2) one_turn_sound(&t, i * S / 50, s.tail);
        float me = at < s.say ? s.me - 8 + 8 * fabs(sin(at * 9)) : -80, tv = s.tv - 10 + 10 * fabs(sin(at * 7 + 1));
        bool answering = at >= s.answer && at < s.answer_end;
        if (answering && s.said) one_turn_said(&t, s.said), s.said = NULL;
        if (s.heard && !heard && at >= s.heard) one_turn_heard(&t, i * S / 50, s.text ? s.text : "電気を消して。"), heard = true;
        one_turn_in_t in = { .now = i * S / 50, .db = me > tv ? me : tv, .live = at >= s.live, .can_hear = !answering,
                             .answering = answering, .working = at >= s.answer_end && at < s.work_end,
                             .finished = at >= s.done, .tail_ms = at < s.answer_end ? 0 : at < s.sound_end ? 200 : 1000 * (at - fmax(s.answer_end, s.sound_end)) };
        bool end = one_turn_step(&t, &in);
        if (shut < 0 && !one_turn_open(&t)) shut = at;
        if (!one_turn_holds(&t)) held = false;
        if (end) { cut = at; return t.why; }
    }
    return "never";
}
#define IS(a, b) do { const char *w = (a); if (strcmp(w, b)) { printf("%d: %s, not %s (shut %.1f cut %.1f)\n", __LINE__, w, b, shut, cut); return 1; } } while (0)
#define NEAR(a, b, d) do { if (fabs((a) - (b)) > (d)) { printf("%d: %.1f, not %.1f\n", __LINE__, (double)(a), (double)(b)); return 1; } } while (0)
int main(void) {
    /* 静かな部屋: 話し終わって約1.2秒で閉じ、返事のあと約2秒で切る */
    IS(play((scene_t){ .say = 3, .answer = 5, .answer_end = 8, .live = 2, .me = -22, .tv = -70, .said = "消しました。" }), "answered");
    NEAR(shut, 4.3, 0.4); NEAR(cut, 10, 0.1);
    /* 「返事は終わり」のあとに、遅れた音が届き続ける */
    IS(play((scene_t){ .say = 3, .answer = 5, .answer_end = 8, .sound_end = 14, .live = 2, .me = -22, .tv = -70, .said = "一、二、三。" }), "answered");
    NEAR(cut, 16, 0.2);
    /* 数を数える間のように、まだ話し終えていない返事の無音では切らない */
    IS(play((scene_t){ .say = 3, .answer = 5, .answer_end = 8, .done = 14, .live = 2, .me = -22, .tv = -70, .said = "一。" }), "answered");
    NEAR(cut, 14.5, 0.1);
    IS(play((scene_t){ .say = 3, .answer = 5, .answer_end = 8, .done = 999, .live = 2, .me = -22, .tv = -70, .said = "一。" }), "answered");
    NEAR(cut, 23.5, 0.1);
    /* 呼んだ声より 16dB 小さいテレビは、同じに終わる */
    IS(play((scene_t){ .say = 3, .answer = 5, .answer_end = 8, .live = 2, .me = -22, .tv = -36, .said = "消しました。" }), "answered");
    NEAR(shut, 4.3, 0.4); NEAR(cut, 10, 0.1);
    /* 声と同じ大きさのテレビ: 10秒で閉じる */
    IS(play((scene_t){ .say = 3, .answer = 12, .answer_end = 14, .live = 2, .me = -22, .tv = -20, .said = "消しました。" }), "answered");
    NEAR(shut, 10, 0.3); NEAR(cut, 16, 0.1);
    /* 依頼を聞き取れたら、テレビが大きくてもすぐ閉じる。言いかけなら、続きを待つ */
    IS(play((scene_t){ .say = 3, .answer = 6, .answer_end = 8, .live = 2, .me = -22, .tv = -20, .said = "消しました。", .heard = 4.5 }), "answered");
    NEAR(shut, 4.5, 0.1);
    IS(play((scene_t){ .say = 7, .answer = 9, .answer_end = 11, .live = 2, .me = -22, .tv = -70, .said = "消しました。", .heard = 4.5, .text = "リビングの電気を。" }), "answered");
    NEAR(shut, 8.3, 0.4);
    assert(one_turn_unfinished("えーと。") && !one_turn_unfinished("今日は何曜日ですか？") && !one_turn_unfinished("エアコンつけて"));
    /* 返事がなくても、テレビだけが鳴り続けていても終わる */
    IS(play((scene_t){ .say = 3, .answer = 999, .live = 2, .me = -22, .tv = -20 }), "no answer");
    NEAR(cut, 22, 0.5);
    IS(play((scene_t){ .answer = 999, .live = 2, .tv = -40 }), "nobody spoke");
    NEAR(cut, 8, 0.1);
    assert(held);
    /* 離れた声で呼ばれ、部屋の雑音しか続かない。「Hey Muse」の終わりも、依頼とは数えない。何も送らずに切る */
    IS(play((scene_t){ .answer = 999, .live = 2, .tv = -48, .caller = -42, .room = -50, .tail = -40 }), "nobody spoke");
    assert(held);
    /* 同じ部屋で、離れた声で頼まれたら、送って答えを聞く */
    IS(play((scene_t){ .say = 3, .answer = 6, .answer_end = 8, .live = 2, .me = -41, .tv = -52, .said = "消しました。", .caller = -43, .room = -52 }), "answered");
    assert(!held);
    NEAR(shut, 4.3, 0.5);
    /* 「Hey」だけなどの短い音は、依頼ではない */
    IS(play((scene_t){ .say = 0.6, .answer = 999, .live = 2, .me = -43, .tv = -70, .caller = -43, .room = -60, .tail = -43 }), "nobody spoke");
    assert(held);
    /* 「Hey Muse」を言っている間は、声が大きくても部屋がうるさくても、言い終えたことにしない */
    for (float me = -45; me <= -10; me += 5) for (float room = -60; room <= me; room += 5) {
        one_turn_t t;
        one_turn_start(&t, 0, me, room);
        t.woke_at = 0;
        for (int i = 0; i < 17; i++) { one_turn_sound(&t, i * S / 50, me); assert(!t.past_wake); }
    }
    /* 呼びかけや雑音だけを聞き取ったと Muse が言えば、答えを聞かずに切る */
    IS(play((scene_t){ .say = 3, .answer = 5, .answer_end = 8, .live = 2, .me = -22, .tv = -70, .said = "はい。", .heard = 4, .text = "Help." }), "heard no request");
    assert(one_turn_nothing("Hey Muse.") && one_turn_nothing("hey") && one_turn_nothing("ヘイ、ミューズ。") && !one_turn_nothing("クーラー") && !one_turn_nothing("Hey Muse 電気消して"));
    /* 聞き返されたら、もう一度聞く。答えなければ切る */
    IS(play((scene_t){ .say = 3, .answer = 5, .answer_end = 8, .live = 2, .me = -22, .tv = -36, .said = "どの部屋の電気ですか？" }), "nobody spoke");
    NEAR(cut, 14.3, 0.1);
    /* 操作の途中では切らない */
    IS(play((scene_t){ .say = 3, .answer = 5, .answer_end = 6, .live = 2, .me = -22, .tv = -36, .said = "確認しますね。", .work_end = 40 }), "answered");
    NEAR(cut, 55, 0.2);
    IS(play((scene_t){ .say = 3, .answer = 5, .answer_end = 6, .live = 2, .me = -22, .tv = -36, .said = "はい。", .work_end = 500 }), "too long");
    NEAR(cut, 120, 0.1);
    /* 長い返事の途中では切らない */
    IS(play((scene_t){ .say = 3, .answer = 5, .answer_end = 150, .live = 2, .me = -22, .tv = -36, .said = "以上です。" }), "too long");
    NEAR(cut, 151.5, 0.1);
    /* 遠くて小さい声でも、Muse が聞き取れば待つ */
    IS(play((scene_t){ .say = 3, .answer = 5, .answer_end = 8, .live = 2, .me = -34, .tv = -70, .said = "はい。", .heard = 4 }), "answered");
    assert(one_turn_asks("どうしますか。") && one_turn_asks("つけましょうか?") && one_turn_asks("部屋を教えてください。"));
    assert(!one_turn_asks("つけました。") && !one_turn_asks("") && one_turn_promises("少々お待ちください。") && !one_turn_promises("消しました"));
    one_turn_t t; one_turn_start(&t, 0, -100, -100);
    for (int i = 0; i < 50; i++) one_turn_said(&t, "長い返事の一部、");
    one_turn_said(&t, "いいですか？");
    assert(one_turn_asks(t.said) && strlen(t.said) == sizeof(t.said) - 1);
}
""")
    program = tmp_path / "t"
    subprocess.run(["gcc", "-Wall", "-Wextra", "-Werror", "-fsanitize=address,undefined", "-I", Path(flash.__file__).parent,
                    tmp_path / "t.c", "-o", program, "-lm"], check=True)
    ran = subprocess.run([program], capture_output=True, text=True)
    assert ran.returncode == 0, ran.stdout + ran.stderr
