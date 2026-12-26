"""音声機器も Muse も使わないテスト。SDK_TESTS に SDK の linux/tests を指定して pytest で動かす。"""
import asyncio
import json
import os
import subprocess
import sys
import threading
import time
from pathlib import Path

import pytest

HERE = Path(__file__).resolve().parent
sys.path[:0] = [str(HERE.parent), os.environ["SDK_TESTS"]]

import terminal  # noqa: E402
import test_pairing  # noqa: E402
from musegadget import config, muse_api, tls  # noqa: E402
from musegadget import pair as pair_module  # noqa: E402
from musegadget.ble_framing import ChunkAssembler, encode_chunks  # noqa: E402

TOKEN = "mgst_" + "A" * 43


@pytest.fixture
def state(tmp_path, monkeypatch):
    monkeypatch.setenv(config.STATE_DIR_ENV, str(tmp_path))
    monkeypatch.delenv(config.SDK_TOKEN_ENV, raising=False)
    monkeypatch.setattr(tls, "client_context", lambda: None)
    return tmp_path


def test_pairing_through_the_pc_bridge(state, monkeypatch):
    """スマートフォン役が PC 越しに登録し、登録とトークンが保存される。"""
    app = test_pairing.APP_GADGET
    monkeypatch.setattr(pair_module, "PairingSession", lambda **kw: test_pairing.make_device(app))
    monkeypatch.setattr(pair_module.network, "is_online", lambda timeout=5.0: True)
    monkeypatch.setattr(pair_module, "BLE_SHUTDOWN_DELAY_S", 0.2)
    monkeypatch.setattr(muse_api, "fetch_vms_with_status", lambda *a: ([{"vm_id": "x"}], 200))
    monkeypatch.setattr(sys, "argv", ["terminal.py", "pair"])
    (state / config.IDENTITY_FILE).write_text(json.dumps({"mac": app["mac"]}))

    to_box, from_pc = os.pipe()
    from_box, to_pc = os.pipe()
    monkeypatch.setattr(sys, "stdin", os.fdopen(to_box))
    monkeypatch.setattr(sys, "stdout", os.fdopen(to_pc, "w"))
    pc, box = os.fdopen(from_pc, "w"), os.fdopen(from_box)
    result = []
    worker = threading.Thread(target=lambda: result.append(terminal.pair_through_pc()), daemon=True)
    worker.start()

    def say(text):
        print(text, file=pc, flush=True)

    phone, assembler = test_pairing.Mobile(app), ChunkAssembler()

    def send(obj):
        for packet in encode_chunks(json.dumps(obj).encode(), 185):
            say("rx " + packet.hex())

    def receive():
        for text in box:
            kind, _, value = text.strip().partition(" ")
            assert kind == "tx", text
            packet = bytes.fromhex(value)
            assert len(packet) <= 182
            message = assembler.feed(packet)
            if message is not None:
                return json.loads(message)

    say(TOKEN)
    assert box.readline().startswith("name MuseGadget")
    say("mtu 185")
    send({"action": "get_device_info"})
    assert receive()["type"] == "device_info"
    send(test_pairing.hello(app))
    receive()
    send(test_pairing.client_finished_record(app))
    phone.tx_counter = 1
    send(phone.seal({
        "action": "provision_v2", "ssid": "", "password": "", "access_token": "a", "refresh_token": "r",
        "token_type": "device", "username": "u", "api_url": "https://hatch-api.meta.ai",
        "api_url_v2": "https://api.muse.ai", "noise_host": "hatch.metaaivm.com"}))
    seen = []
    while "auth_ok" not in seen:
        seen.append(phone.open(receive())["status"])
    worker.join(5)
    assert result == [0]
    assert box.readline() == "result paired\n"
    assert json.loads((state / config.PAIRING_FILE).read_text())["access_token"] == "a"
    saved = state / config.SDK_TOKEN_FILE
    assert saved.read_text() == TOKEN and saved.stat().st_mode & 0o077 == 0


def test_muse_gets_no_commands(state):
    commands = terminal.NoCommands()
    assert commands.specs(node_id="x") == {}
    assert commands.run("system.run", {"command": ["id"]})["ok"] is False


def test_an_old_token_is_refreshed_while_connected(state, monkeypatch):
    monkeypatch.setattr(terminal, "TOKEN_CHECK_S", 0.01)
    monkeypatch.setattr(muse_api, "refresh_device_token",
                        lambda *a: ({"access_token": "new", "refresh_token": "new-r"}, 200))
    config.save_pairing({"access_token": "old", "refresh_token": "old-r", "token_type": "device",
                         "node_id": "gadget-abcdef", "access_token_saved_at": int(time.time()) - 4 * 3600})
    link = terminal.Link(identity=terminal.identity.load_or_create(), executor=terminal.NoCommands())

    async def scenario():
        task = asyncio.create_task(link.keep_token_fresh())
        for _ in range(200):
            await asyncio.sleep(0.02)
            if config.load_json(config.PAIRING_FILE)["access_token"] == "new":
                break
        task.cancel()

    asyncio.run(scenario())
    assert config.load_json(config.PAIRING_FILE)["access_token"] == "new"


def test_terminal_connects_and_waits_for_the_microphone(state):
    """模擬の Muse に端末として登録し、音声機器がなければ落ちずに待ち、止めれば終わる。"""
    config.save_pairing({"access_token": "a", "refresh_token": "r", "token_type": "device",
                         "node_id": "gadget-abcdef", "access_token_saved_at": int(time.time())})
    env = {**os.environ, "FAKE_MUSE_DIR": str(state), "VOICE_CARD": "NoSuchCard",
           "PYTHONPATH": f"{HERE}:{os.environ['SDK_TESTS']}"}
    child = subprocess.Popen([sys.executable, str(HERE.parent / "terminal.py")], env=env,
                             stderr=subprocess.PIPE, text=True)
    timer = threading.Timer(30, child.kill)
    timer.start()
    for text in child.stderr:
        if "NoSuchCard" in text:
            break
    else:
        pytest.fail("待機の案内が出ない")
    child.terminate()
    assert child.wait() == 0
    timer.cancel()
    registered = json.loads((state / "muse.log").read_text().splitlines()[0].partition(" ")[2])
    assert registered["display_name"] == "音声端末" and not registered.get("commands_v2")
