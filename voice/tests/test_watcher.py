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
