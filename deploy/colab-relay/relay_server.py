#!/usr/bin/env python3
"""Single-process Mynah relay. Run beside index.html with RELAY_TOKEN in the environment.

TLS terminates at the HTTP ingress. This small RFC 6455 transport is also used
by worker_client.py so the prototype needs only Python 3.10+ on both sides.
"""
import asyncio
import base64
import hashlib
import hmac
import json
import os
from pathlib import Path
import secrets
import struct

MAX_MESSAGE = 1024 * 1024
HEARTBEAT_TIMEOUT = 30
WRITE_TIMEOUT = 3
XOR_TABLES = [bytes(b ^ n for b in range(256)) for n in range(256)]


def accept_key(key):
    # RFC 6455 §4.2.2 handshake, independent of relay authentication.
    data = key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
    return base64.b64encode(hashlib.sha1(data.encode("ascii")).digest()).decode()


def mask(data, key):
    # Apply the repeating four-byte WebSocket mask without running a Python
    # loop over every pixel of every frame on the relay's event loop.
    result = bytearray(data)
    for i, value in enumerate(key):
        result[i::4] = result[i::4].translate(XOR_TABLES[value])
    return bytes(result)


class WebSocket:
    """One reader per socket. Control messages are JSON objects, media is bytes."""

    def __init__(self, reader, writer, *, client=False):
        self.reader = reader
        self.writer = writer
        self.client = client

    async def _write(self, opcode, data):
        size = len(data)
        if size > MAX_MESSAGE:
            raise ValueError("oversized message")
        header = bytearray([0x80 | opcode, 0x80 if self.client else 0])
        if size < 126:
            header[1] |= size
        elif size <= 65535:
            header[1] |= 126
            header.extend(struct.pack("!H", size))
        else:
            header[1] |= 127
            header.extend(struct.pack("!Q", size))
        if self.client:
            key = secrets.token_bytes(4)
            header.extend(key)
            data = mask(data, key)
        # A complete frame enters the transport before any other sender can run.
        self.writer.write(header + data)
        await asyncio.wait_for(self.writer.drain(), WRITE_TIMEOUT)

    async def send(self, message):
        if isinstance(message, bytes):
            await self._write(2, message)
        else:
            await self._write(1, json.dumps(message, separators=(",", ":")).encode())

    async def recv(self):
        data = bytearray()
        kind = None
        read = self.reader.readexactly
        while True:
            flags, length = await read(2)
            opcode = flags & 15
            if flags & 0x70 or bool(length & 128) == self.client:
                raise ValueError("invalid flags or masking")
            size = length & 127
            if size == 126:
                size = int.from_bytes(await read(2), "big")
            elif size == 127:
                size = int.from_bytes(await read(8), "big")
            if opcode >= 8:
                if size > 125 or not flags & 128:
                    raise ValueError("invalid control frame")
            elif len(data) + size > MAX_MESSAGE:
                raise ValueError("oversized message")
            key = await read(4) if not self.client else None
            chunk = await read(size)
            if key:
                chunk = mask(chunk, key)
            if opcode == 8:
                raise EOFError
            if opcode == 9:
                await self._write(10, chunk)
                continue
            if opcode == 10:
                continue
            if kind is None and opcode in (1, 2):
                kind = opcode
            elif kind is None or opcode != 0:
                raise ValueError("invalid continuation")
            data.extend(chunk)
            if flags & 128:
                break
        if kind == 2:
            return bytes(data)
        obj = json.loads(data.decode("utf-8"))
        if not isinstance(obj, dict):
            raise ValueError("expected a JSON object")
        return obj

    async def close(self, code=1000):
        if not self.writer.is_closing():
            try:
                await self._write(8, struct.pack("!H", code))
            except (OSError, asyncio.TimeoutError):
                pass
            finally:
                self.writer.close()


async def read_headers(reader):
    raw = await reader.readuntil(b"\r\n\r\n")
    if len(raw) > 16384:
        raise ValueError("oversized HTTP headers")
    first, *lines = raw[:-4].decode("latin-1").split("\r\n")
    headers = {}
    for line in lines:
        key, value = line.split(":", 1)
        headers[key.lower()] = value.strip()
    return first, headers


def is_upgrade(headers):
    connection = headers.get("connection", "").lower().split(",")
    return (headers.get("upgrade", "").lower() == "websocket"
            and "upgrade" in (s.strip() for s in connection))


async def http_reply(writer, status, body, mime="application/json"):
    if isinstance(body, dict):
        body = json.dumps(body).encode()
    writer.write((
        f"HTTP/1.1 {status}\r\nContent-Type: {mime}\r\nContent-Length: {len(body)}\r\n"
        "Cache-Control: no-store\r\nX-Content-Type-Options: nosniff\r\n"
        "X-Frame-Options: DENY\r\nConnection: close\r\n\r\n"
    ).encode() + body)
    await asyncio.wait_for(writer.drain(), WRITE_TIMEOUT)


async def forward(peer, message):
    # Disconnect a stalled consumer rather than queueing unbounded video/audio.
    try:
        await peer.send(message)
    except (OSError, asyncio.TimeoutError):
        peer.writer.transport.abort()


class Hub:
    """One live assignment. Only the worker link carries session IDs."""

    def __init__(self, token, heartbeat_timeout=HEARTBEAT_TIMEOUT):
        if not token:
            raise ValueError("RELAY_TOKEN is required")
        self.token = token.encode()
        self.heartbeat_timeout = heartbeat_timeout
        self.worker = None
        self.browsers = set()
        self.owner = None
        self.session = 0

    def status(self):
        return {"worker_online": self.worker is not None}

    async def handle(self, reader, writer):
        ws = None
        try:
            request, headers = await asyncio.wait_for(read_headers(reader), 5)
            method, path, version = request.split()
            if method != "GET" or version != "HTTP/1.1":
                return await http_reply(writer, "400 Bad Request", {})
            if path == "/health":
                return await http_reply(writer, "200 OK", {"ok": True})
            if path == "/status":
                return await http_reply(writer, "200 OK", self.status())
            if path in ("/", "/index.html"):
                page = Path(__file__).with_name("index.html").read_bytes()
                return await http_reply(writer, "200 OK", page, "text/html; charset=utf-8")
            if path not in ("/worker", "/browser"):
                return await http_reply(writer, "404 Not Found", {})
            key = headers.get("sec-websocket-key", "")
            if (not is_upgrade(headers) or headers.get("sec-websocket-version") != "13"
                    or len(base64.b64decode(key, validate=True)) != 16):
                return await http_reply(writer, "400 Bad Request", {})
            writer.write((
                "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\n"
                f"Connection: Upgrade\r\nSec-WebSocket-Accept: {accept_key(key)}\r\n\r\n"
            ).encode())
            ws = WebSocket(reader, writer)
            auth = await asyncio.wait_for(ws.recv(), 5)
            if not self.authorized(auth, path):
                return await ws.close(1008)
            del auth
            if path == "/worker":
                await self.serve_worker(ws)
            else:
                await self.serve_browser(ws)
        except (EOFError, OSError, asyncio.TimeoutError):
            pass
        except (ValueError, RecursionError, asyncio.LimitOverrunError):
            if ws:
                await ws.close(1002)
            else:
                await http_reply(writer, "400 Bad Request", {})
        finally:
            if ws:
                await ws.close()
            writer.close()

    def authorized(self, auth, path):
        if not isinstance(auth, dict) or auth.get("type") != "auth":
            return False
        if path == "/worker" and (auth.get("engine") != "flashhead" or self.worker):
            return False
        token = auth.get("token")
        return isinstance(token, str) and hmac.compare_digest(token.encode(), self.token)

    async def announce(self):
        event = {"type": "status", **self.status()}
        await asyncio.gather(*(forward(ws, event) for ws in self.browsers))

    async def serve_worker(self, ws):
        self.worker = ws
        clock = asyncio.get_running_loop().time
        deadline = clock() + self.heartbeat_timeout
        try:
            await ws.send({"type": "registered"})
            await self.announce()
            while True:
                data = await asyncio.wait_for(ws.recv(), deadline - clock())
                if isinstance(data, bytes):
                    if len(data) <= 4:
                        raise ValueError("missing session or frame")
                    session, output = int.from_bytes(data[:4], "big"), data[4:]
                elif data.get("type") == "heartbeat":
                    deadline = clock() + self.heartbeat_timeout
                    await ws.send({"type": "heartbeat"})
                    continue
                else:
                    session = data.get("session")
                    if data.get("type") not in ("result", "error"):
                        raise ValueError("unknown worker message")
                    output = control(data)
                if self.owner and session == self.session:
                    await forward(self.owner, output)
        finally:
            self.worker = self.owner = None
            await self.announce()

    async def release(self, ws):
        if self.owner is ws:
            self.owner = None
            await forward(self.worker, {"type": "stop", "session": self.session})

    async def serve_browser(self, ws):
        self.browsers.add(ws)
        try:
            await ws.send({"type": "status", **self.status()})
            while True:
                data = await ws.recv()
                if isinstance(data, dict) and data.get("type") == "stop":
                    await self.release(ws)
                    continue
                if not self.worker or (self.owner and self.owner is not ws):
                    reason = "busy" if self.worker else "offline"
                    await ws.send({"type": "error", "message": reason})
                    continue
                if isinstance(data, bytes):
                    if not data or len(data) % 4 or len(data) > MAX_MESSAGE - 4:
                        raise ValueError("expected float32 audio")
                elif data.get("type") != "test":
                    raise ValueError("unknown browser message")
                else:
                    data = control(data)
                if self.owner is None:
                    self.owner = ws
                    self.session = (self.session + 1) % 2**32
                    await forward(self.worker, {"type": "start", "session": self.session})
                    if self.owner is not ws:  # worker disconnected during the write
                        continue
                if isinstance(data, bytes):
                    message = self.session.to_bytes(4, "big") + data
                else:
                    message = {**data, "session": self.session}
                await forward(self.worker, message)
        finally:
            self.browsers.remove(ws)
            await self.release(ws)


def control(data):
    # Only admit the public fields. Never forward credentials or routing overrides.
    message = data.get("message")
    if not isinstance(message, str) or len(message) > 4096:
        raise ValueError("invalid message")
    return {"type": data["type"], "message": message}


async def main():
    token = os.environ.get("RELAY_TOKEN")
    if not token:
        raise SystemExit("Set RELAY_TOKEN in the environment.")
    port = int(os.environ.get("PORT", "8080"))
    server = await asyncio.start_server(Hub(token).handle, "0.0.0.0", port)
    try:
        print(f"Mynah relay listening on 0.0.0.0:{port}", flush=True)
        # start_server already accepts requests. On Ctrl+C let asyncio.run
        # cancel live socket handlers before waiting for clients to go away.
        await asyncio.Future()
    finally:
        server.close()


if __name__ == "__main__":
    try:
        asyncio.run(main())
    except KeyboardInterrupt:
        pass
