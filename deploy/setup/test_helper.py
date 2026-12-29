import io
import json
import os
import unittest
from unittest.mock import Mock, patch

import helper


def request(method, path, body=b""):
    """Exercise the HTTP handler in memory, without opening a socket."""
    head = f"{method} {path} HTTP/1.0\r\nContent-Length: {len(body)}\r\n\r\n"
    sock = Mock()
    sock.makefile.return_value = io.BytesIO(head.encode() + body)
    response = io.BytesIO()
    sock.sendall.side_effect = response.write
    helper.H(sock, ("127.0.0.1", 0), None)
    headers, data = response.getvalue().decode().split("\r\n\r\n", 1)
    return int(headers.split()[1]), data


def inline_thread(target, args, daemon):
    return Mock(start=lambda: target(*args))


@patch.dict(helper._JOBS, clear=True)
@patch.dict(helper._CONFIG, clear=True)
@patch.dict(os.environ, {"GPU": "5", "PATH": "/bin"}, clear=True)
@patch.object(helper, "_write_env", lambda: None)
@patch.object(helper.threading, "Thread", inline_thread)
@patch.object(helper.subprocess, "Popen")
class DispatchTest(unittest.TestCase):
    def test_script_and_stream(self, popen):
        for key, filename, code in [
            ("llm", "ollama.sh", 0),
            ("llm", "ollama.sh", 23),
            ("tts", "tts.sh", 0),
            ("avatar", "avatar.sh", 0),
            ("launch", "launch.sh", 0),
        ]:
            with self.subTest(key=key, code=code):
                popen.reset_mock()
                popen.return_value.stdout = io.StringIO("setup output\n")
                popen.return_value.wait.return_value = code
                if key == "launch":
                    status, body = request("POST", "/api/launch")
                else:
                    status, body = request("POST", "/api/provision/" + key, b'{"gpu": 0}')
                self.assertEqual(status, 202)
                self.assertEqual(json.loads(body), {"started": key})
                popen.assert_called_once()
                args, kwargs = popen.call_args
                self.assertEqual(args[0], ["bash", os.path.join(helper.SCRIPTS, filename)])
                self.assertEqual(kwargs["env"]["GPU"], "5" if key == "launch" else "0")
                self.assertEqual(kwargs["env"]["PATH"], "/bin")
                self.assertTrue(helper._JOBS[key]["done"])
                self.assertEqual(helper._JOBS[key]["code"], code)

                status, stream = request("GET", f"/api/provision/{key}/stream")
                self.assertEqual(status, 200)
                self.assertIn('data: {"line": "setup output"}\n\n', stream)
                self.assertTrue(stream.endswith('event: done\ndata: {"code": %d}\n\n' % code))

    def test_unknown_component(self, popen):
        popen.side_effect = AssertionError("unexpected script launch")
        for key in ("ollama", "launch", "unknown"):
            with self.subTest(key=key):
                status, body = request("POST", "/api/provision/" + key)
                self.assertEqual(status, 404)
                self.assertEqual(json.loads(body), {"error": "unknown component"})
        popen.assert_not_called()
        self.assertEqual(helper._JOBS, {})

    def test_unmapped_script_is_not_dispatched(self, popen):
        popen.side_effect = AssertionError("unexpected script launch")
        with self.assertRaises(KeyError):
            helper._run_script("ollama")
        popen.assert_not_called()
        self.assertEqual(helper._JOBS, {})
