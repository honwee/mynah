"""Listener regressions without gRPC, models or a GPU."""
import logging
import os
import unittest
from unittest.mock import Mock, patch

from workers import worker_bind


@patch.dict(os.environ, clear=True)
class WorkerBindTest(unittest.TestCase):
    def assert_listeners(self, grpc_endpoint, http_host):
        self.assertEqual(worker_bind.bind_host("0.0.0.0"), http_host)
        server = Mock()
        server.add_insecure_port.return_value = 9401
        log = logging.getLogger("test-worker")
        with self.assertLogs(log, level="INFO") as logs:
            worker_bind.start_grpc(server, worker_bind.bind_host(), 9401, log, "test worker")
        server.add_insecure_port.assert_called_once_with(grpc_endpoint)
        server.start.assert_called_once_with()
        self.assertIn(grpc_endpoint, logs.output[0])

    def test_unset_keeps_defaults(self):
        self.assert_listeners("[::]:9401", "0.0.0.0")

    def test_empty_keeps_defaults(self):
        os.environ["MYNAH_WORKER_BIND"] = ""
        self.assert_listeners("[::]:9401", "0.0.0.0")

    def test_ipv4(self):
        os.environ["MYNAH_WORKER_BIND"] = "127.0.0.1"
        self.assert_listeners("127.0.0.1:9401", "127.0.0.1")

    def test_ipv6_brackets_only_on_grpc_endpoint(self):
        os.environ["MYNAH_WORKER_BIND"] = "::1"
        self.assert_listeners("[::1]:9401", "::1")

    def test_logs_assigned_port(self):
        server = Mock()
        server.add_insecure_port.return_value = 41234
        log = logging.getLogger("test-worker")
        with self.assertLogs(log, level="INFO") as logs:
            worker_bind.start_grpc(server, "::1", 0, log, "test worker")
        server.add_insecure_port.assert_called_once_with("[::1]:0")
        self.assertIn("[::1]:41234", logs.output[0])

    def test_invalid_never_falls_back_to_wildcard(self):
        for value in (" ", "localhost", "127.0.0.1:9401", "256.0.0.1", ":::1", "[::1]", "::1%eth0"):
            with self.subTest(value=value):
                os.environ["MYNAH_WORKER_BIND"] = value
                with self.assertRaisesRegex(ValueError, "MYNAH_WORKER_BIND"):
                    worker_bind.bind_host()

    def test_failed_bind_never_starts_or_reports_ready(self):
        server, log = Mock(), Mock()
        server.add_insecure_port.return_value = 0
        with self.assertRaisesRegex(RuntimeError, r"\[::1\]:9401"):
            worker_bind.start_grpc(server, "::1", 9401, log, "test worker")
        server.start.assert_not_called()
        log.info.assert_not_called()


if __name__ == "__main__":
    unittest.main()
