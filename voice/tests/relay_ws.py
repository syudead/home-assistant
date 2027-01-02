"""iPad の声の中継に、標準の機能だけで1つ頼んで返事をもらう。試験の間、iPad の呼びかけを Muse へつながせないために使う。

  python relay_ws.py wss://.../api/voice pause 30     30分、通話を始めない(0 ですぐ戻す)
  python relay_ws.py wss://.../api/voice recent       最近の呼びかけ
"""
import base64
import json
import os
import socket
import ssl
import struct
import sys
import time
from urllib.parse import urlsplit


def ask(address, message, want, seconds=10):
    u = urlsplit(address)
    s = socket.create_connection((u.hostname, u.port or (443 if u.scheme == "wss" else 80)), seconds)
    if u.scheme == "wss":
        s = ssl.create_default_context().wrap_socket(s, server_hostname=u.hostname)
    with s:
        f = s.makefile("rb")
        origin = f"{'https' if u.scheme == 'wss' else 'http'}://{u.netloc}"
        s.sendall((f"GET {u.path} HTTP/1.1\r\nHost: {u.netloc}\r\nOrigin: {origin}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"
                   f"Sec-WebSocket-Key: {base64.b64encode(os.urandom(16)).decode()}\r\nSec-WebSocket-Version: 13\r\n\r\n").encode())
        status = f.readline().decode()
        if " 101 " not in status:
            raise ConnectionError(status.strip())
        while f.readline().strip():
            pass
        body, mask = json.dumps(message).encode(), os.urandom(4)
        assert len(body) < 126
        s.sendall(bytes([0x81, 0x80 | len(body)]) + mask + bytes(b ^ mask[i % 4] for i, b in enumerate(body)))
        end, text = time.monotonic() + seconds, b""
        while time.monotonic() < end:
            head = f.read(2)
            if len(head) < 2:
                break
            n = head[1] & 127
            if n > 125:
                n = struct.unpack(">H" if n == 126 else ">Q", f.read(2 if n == 126 else 8))[0]
            data, kind = f.read(n), head[0] & 15
            if kind == 8:
                break
            if kind in (0, 1):
                text += data
                if head[0] & 128:
                    m, text = json.loads(text), b""
                    if m.get("t") == want:
                        return m
    raise ConnectionError(f"{want} の返事がありません")


def pause(address, minutes):
    """止まったと確かめられなければ例外になる"""
    got = ask(address, {"t": "pause", "minutes": minutes}, "paused")["minutes"]
    if abs(got - minutes) > 1:
        raise ConnectionError(f"{minutes} 分を頼んで、{got} 分と返った")


if __name__ == "__main__":
    if sys.argv[2] == "pause":
        pause(sys.argv[1], float(sys.argv[3]))
        print("済み")
    else:
        print(json.dumps(ask(sys.argv[1], {"t": "recent"}, "recent"), ensure_ascii=False))
