#!/usr/bin/env python3
"""Outbound FlashHead relay worker. Use --mock for the GPU-free transport demo."""
import argparse
import asyncio
import base64
import math
import os
import secrets
import ssl
import struct
from urllib.parse import urlsplit
import zlib

from relay_server import HEARTBEAT_TIMEOUT, WebSocket, accept_key, is_upgrade, read_headers


def parse_origin(origin):
    url = urlsplit(origin)
    if (not url.hostname or url.username is not None or url.scheme not in ("ws", "wss")
            or url.path not in ("", "/") or url.query or url.fragment
            or any(ord(c) <= 32 for c in origin) or url.port == 0):
        raise ValueError("expected a WebSocket origin")
    if url.scheme == "ws" and url.hostname not in ("127.0.0.1", "localhost", "::1"):
        raise ValueError("only loopback may use ws://")
    return url


async def connect(origin, path):
    url = parse_origin(origin)
    tls = ssl.create_default_context() if url.scheme == "wss" else None
    reader, writer = await asyncio.wait_for(asyncio.open_connection(
        url.hostname, url.port or (443 if tls else 80), ssl=tls,
    ), 20)
    try:
        key = base64.b64encode(secrets.token_bytes(16)).decode()
        writer.write((
            f"GET {path} HTTP/1.1\r\nHost: {url.netloc}\r\n"
            "Upgrade: websocket\r\nConnection: Upgrade\r\n"
            f"Sec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\n\r\n"
        ).encode("ascii"))
        response, headers = await asyncio.wait_for(read_headers(reader), 20)
        if (response.split()[:2] != ["HTTP/1.1", "101"] or not is_upgrade(headers)
                or headers.get("sec-websocket-accept") != accept_key(key)):
            raise ConnectionError("WebSocket upgrade failed")
        return WebSocket(reader, writer, client=True)
    except BaseException:
        writer.close()
        raise


def mock_frame(index):
    """A changing test waveform, encoded directly as a 320x180 RGB PNG."""
    def chunk(name, data):
        return (struct.pack("!I", len(data)) + name + data
                + struct.pack("!I", zlib.crc32(name + data)))

    width, height = 320, 180
    rows = [bytearray(b"\0" + b"\x10\x23\x33" * width) for _ in range(height)]
    for x in range(0, width, 4):
        amplitude = 3 + int(62 * abs(math.sin(x / 31 + index * 0.55) * math.cos(x / 13)))
        color = b"\xff\xb2\x69" if x // 4 == index % 80 else b"\x57\xdc\xc6"
        for y in range(90 - amplitude, 90 + amplitude):
            rows[y][1 + 3*x:7 + 3*x] = color * 2
    header = struct.pack("!IIBBBBB", width, height, 8, 2, 0, 0, 0)
    return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", header)
            + chunk(b"IDAT", zlib.compress(b"".join(rows))) + chunk(b"IEND", b""))


async def heartbeats(ws):
    while True:
        await asyncio.sleep(10)
        await ws.send({"type": "heartbeat"})


async def run_mock(ws):
    """Handle a registered connection without buffering inputs or idle frames.

    Real FlashHead integration point: replace this handler's synthetic producer.
    In the GPU environment, before registration, set cwd and sys.path as in
    workers/avatar/server.py, import FlashHeadEngine from flashhead_engine,
    load the Lite checkpoints and Luna condition image, then warmup(2).
    On start call engine.start_session(str(session), av_chunks=False). Decode
    audio after the 4-byte ID as mono '<f4' and call engine.push_audio(pcm).
    Off the event loop, drain (gen, index, rgb) from read_video_frame(timeout),
    PNG-encode RGB and send each frame with its original session prefix.
    Bound pending chunks and call engine.close_session() on stop or link loss.
    The wrapper imports torch and the external pipeline at import time.
    """
    clock = asyncio.get_running_loop().time
    deadline = clock() + HEARTBEAT_TIMEOUT
    session = None
    index = 0
    ping = asyncio.create_task(heartbeats(ws))
    try:
        while True:
            data = await asyncio.wait_for(ws.recv(), deadline - clock())
            if isinstance(data, bytes):
                if session is None or int.from_bytes(data[:4], "big") != session:
                    continue
                # data[4:] holds float32 PCM. The mock needs only its arrival.
            elif data["type"] == "heartbeat":
                deadline = clock() + HEARTBEAT_TIMEOUT
                continue
            elif data["type"] == "start":
                session = data["session"]
                index = 0
                continue
            elif data["type"] == "stop":
                session = None
                continue
            elif data["type"] == "test" and session is not None and data["session"] == session:
                await ws.send({"type": "result", "session": session, "message": data["message"]})
            else:
                raise ValueError("unexpected control")
            index += 1
            await ws.send(session.to_bytes(4, "big") + mock_frame(index))
    finally:
        ping.cancel()
        await asyncio.gather(ping, return_exceptions=True)


async def run(origin, token):
    delay = 1
    while True:
        try:
            ws = await connect(origin, "/worker")
            try:
                await ws.send({"type": "auth", "engine": "flashhead", "token": token})
                if await asyncio.wait_for(ws.recv(), 5) != {"type": "registered"}:
                    raise ConnectionError("registration failed")
                print("FlashHead mock registered", flush=True)
                delay = 1
                await run_mock(ws)
            finally:
                await ws.close()
        except (EOFError, OSError, asyncio.TimeoutError, asyncio.LimitOverrunError,
                ValueError, KeyError, RecursionError):
            print(f"Worker disconnected or registration rejected. Retrying in {delay}s.", flush=True)
            await asyncio.sleep(delay)
            delay = min(30, 2 * delay)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--relay", required=True, help="wss://HOST or ws://127.0.0.1:8080")
    parser.add_argument("--mock", action="store_true", help="generate PNG test frames")
    args = parser.parse_args()
    if not args.mock:
        parser.error("GPU integration is pending. Use --mock or run the T4 benchmark notebook.")
    token = os.environ.get("RELAY_TOKEN")
    if not token:
        parser.error("set RELAY_TOKEN in the environment")
    try:
        parse_origin(args.relay)
    except ValueError:
        parser.error("use a wss:// origin with no credentials or path (ws:// only on loopback)")
    try:
        asyncio.run(run(args.relay, token))
    except KeyboardInterrupt:
        pass


if __name__ == "__main__":
    main()
