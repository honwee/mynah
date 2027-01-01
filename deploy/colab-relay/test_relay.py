"""Loopback protocol tests. Run python3 -B -m unittest discover -s deploy/colab-relay."""

import asyncio
import json
import secrets
import struct
import unittest
from contextlib import suppress

import relay_server
import worker_client


TEST = {"type": "test", "message": "Hello, Mynah!"}
RESULT = {"type": "result", "message": TEST["message"]}
ONLINE = {"type": "status", "worker_online": True}
OFFLINE = {"type": "status", "worker_online": False}
PCM = struct.pack("<f", 0.125) * 320
PNG = b"\x89PNG\r\n\x1a\n"


async def receive(ws):
    return await asyncio.wait_for(ws.recv(), 3)


class RelayTest(unittest.IsolatedAsyncioTestCase):
    def test_worker_rejects_unsafe_origins(self):
        for origin in (
            "ws://example.org", "wss://operator@example.org", "wss://example.org/?debug=1"
        ):
            with self.subTest(origin=origin), self.assertRaises(ValueError):
                worker_client.parse_origin(origin)

    async def start(self, heartbeat_timeout=30):
        self.token = secrets.token_urlsafe()
        hub = relay_server.Hub(self.token, heartbeat_timeout=heartbeat_timeout)
        server = await asyncio.start_server(hub.handle, "127.0.0.1", 0)
        self.addAsyncCleanup(server.wait_closed)
        self.addCleanup(server.close)
        self.port = server.sockets[0].getsockname()[1]
        self.origin = f"ws://127.0.0.1:{self.port}"

    async def get(self, path):
        reader, writer = await asyncio.open_connection("127.0.0.1", self.port)
        try:
            request = f"GET {path} HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n"
            writer.write(request.encode())
            response = await asyncio.wait_for(reader.read(), 3)
            head, body = response.split(b"\r\n\r\n", 1)
            self.assertEqual(head.split()[1], b"200")
            return json.loads(body)
        finally:
            writer.close()
            await writer.wait_closed()

    async def authenticate(self, path, token):
        ws = await worker_client.connect(self.origin, path)
        self.addAsyncCleanup(ws.close)
        auth = {"type": "auth", "token": token}
        if path == "/worker":
            auth["engine"] = "flashhead"
        await ws.send(auth)
        return ws

    async def worker(self):
        ws = await self.authenticate("/worker", self.token)
        self.assertEqual(await receive(ws), {"type": "registered"})
        return ws

    async def browser(self, status=ONLINE):
        ws = await self.authenticate("/browser", self.token)
        self.assertEqual(await receive(ws), status)
        return ws

    async def assign(self, browser, worker):
        await browser.send(TEST)
        start = await receive(worker)
        self.assertEqual(start["type"], "start")
        session = start["session"]
        self.assertEqual(await receive(worker), dict(TEST, session=session))
        return session

    async def test_reject_bad_credentials_on_both_paths(self):
        await self.start()
        for path in ("/worker", "/browser"):
            with self.subTest(path=path):
                ws = await self.authenticate(path, secrets.token_urlsafe())
                with self.assertRaises(EOFError):
                    await receive(ws)
        self.assertEqual(await self.get("/status"), {"worker_online": False})

    async def test_presence_disconnect_and_replacement(self):
        await self.start()
        self.assertEqual(await self.get("/health"), {"ok": True})
        browser = await self.browser(OFFLINE)
        await browser.send(TEST)
        self.assertEqual(await receive(browser), {"type": "error", "message": "offline"})
        worker = await self.worker()
        self.assertEqual(await receive(browser), ONLINE)
        self.assertEqual(await self.get("/status"), {"worker_online": True})
        await self.assign(browser, worker)
        await worker.close()
        self.assertEqual(await receive(browser), OFFLINE)
        self.assertEqual(await self.get("/status"), {"worker_online": False})
        self.assertEqual(await self.get("/health"), {"ok": True})
        replacement = await self.worker()
        self.assertEqual(await receive(browser), ONLINE)
        await self.assign(browser, replacement)

    async def test_second_worker_cannot_take_over(self):
        await self.start()
        worker = await self.worker()
        other = await self.authenticate("/worker", self.token)
        with self.assertRaises(EOFError):
            await receive(other)
        await self.assign(await self.browser(), worker)

    async def test_control_messages_both_directions(self):
        await self.start()
        worker = await self.worker()
        browser = await self.browser()
        session = await self.assign(browser, worker)
        await worker.send(dict(RESULT, session=session))
        self.assertEqual(await receive(browser), RESULT)
        await browser.send({"type": "stop"})
        self.assertEqual(await receive(worker), {"type": "stop", "session": session})

    async def test_audio_first_and_large_frame(self):
        await self.start()
        worker = await self.worker()
        browser = await self.browser()
        await browser.send(PCM)
        start = await receive(worker)
        self.assertEqual(start["type"], "start")
        prefix = struct.pack("!I", start["session"])
        self.assertEqual(await receive(worker), prefix + PCM)
        frame = PNG + bytes(65536)  # Exercise WebSocket 64-bit payload lengths.
        await worker.send(prefix + frame)
        self.assertEqual(await receive(browser), frame)

    async def test_partial_float_rejected_before_assignment(self):
        await self.start()
        worker = await self.worker()
        browser = await self.browser()
        await browser.send(PCM[:-1])
        with self.assertRaises(EOFError):
            await receive(browser)
        await self.assign(await self.browser(), worker)

    async def test_fragmented_audio_with_interleaved_ping(self):
        await self.start()
        worker = await self.worker()
        browser = await self.browser()
        # Split inside a sample. The relay must assemble the full WebSocket
        # message before checking PCM alignment or assigning a session.
        for flags, chunk in ((0x02, PCM[:3]), (0x89, b"ping"), (0x80, PCM[3:16])):
            mask = secrets.token_bytes(4)
            data = bytes(b ^ mask[i % 4] for i, b in enumerate(chunk))
            browser.writer.write(bytes([flags, 128 | len(chunk)]) + mask + data)
        await browser.writer.drain()
        pong = await asyncio.wait_for(browser.reader.readexactly(6), 3)
        self.assertEqual(pong, b"\x8a\x04ping")
        start = await receive(worker)
        self.assertEqual(await receive(worker), struct.pack("!I", start["session"]) + PCM[:16])

    async def test_reject_unmasked_or_oversized_message(self):
        await self.start()
        oversized = b"\x82\xff" + struct.pack("!Q", relay_server.MAX_MESSAGE + 1)
        for header in (b"\x81\x00", oversized):
            browser = await self.browser(OFFLINE)
            browser.writer.write(header)
            with self.assertRaises(EOFError):
                await receive(browser)

    async def test_busy_disconnect_and_late_output(self):
        await self.start()
        worker = await self.worker()
        first = await self.browser()
        second = await self.browser()
        old = await self.assign(first, worker)
        await second.send(TEST)
        self.assertEqual(await receive(second), {"type": "error", "message": "busy"})
        await first.close()
        self.assertEqual(await receive(worker), {"type": "stop", "session": old})
        new = await self.assign(second, worker)
        self.assertNotEqual(new, old)
        await worker.send(dict(RESULT, session=old, message="stale"))
        await worker.send(struct.pack("!I", old) + PNG)
        await worker.send(dict(RESULT, session=new))
        self.assertEqual(await receive(second), RESULT)

    async def test_heartbeat_renews_then_expires(self):
        await self.start(heartbeat_timeout=0.75)
        worker = await self.worker()
        browser = await self.browser()
        heartbeat = {"type": "heartbeat"}
        # Run past the initial deadline, then stop sending and await the event.
        for _ in range(4):
            await asyncio.sleep(0.25)
            await worker.send(heartbeat)
            self.assertEqual(await receive(worker), heartbeat)
        self.assertEqual(await receive(browser), OFFLINE)
        self.assertEqual(await self.get("/status"), {"worker_online": False})
        with self.assertRaises(EOFError):
            await receive(worker)

    async def test_mock_generates_png_for_test_and_audio(self):
        await self.start()
        worker = await self.worker()
        browser = await self.browser()
        mock = asyncio.create_task(worker_client.run_mock(worker))
        try:
            await browser.send(TEST)
            self.assertEqual(await receive(browser), RESULT)
            self.assertTrue((await receive(browser)).startswith(PNG))
            await browser.send(PCM)
            self.assertTrue((await receive(browser)).startswith(PNG))
        finally:
            mock.cancel()
            with suppress(asyncio.CancelledError):
                await mock


if __name__ == "__main__":
    unittest.main()
