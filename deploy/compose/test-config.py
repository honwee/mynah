#!/usr/bin/env python3
"""Static contracts for the committed Compose files. Never load a local .env."""
import re
import sys
import unittest
from graphlib import TopologicalSorter
from pathlib import Path

try:
    import yaml
except ModuleNotFoundError:
    print("SKIP static Compose checks (PyYAML is unavailable)")
    sys.exit(0)

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]


def assignments(entries):
    return dict(entry.split("=", 1) for entry in entries if "=" in entry)


def check_manifest(config, example, flags, placeholders=()):
    # Scan every opener, even in nested defaults. Parsed YAML excludes comments.
    required = set(re.findall(r"\$\{(\w+):\?", str(config)))
    for key in sorted(required):
        if key not in example or (not example[key] and key not in placeholders):
            raise ValueError(f"missing required variable in example: {key}")

    services = config["services"]
    dependencies = {}
    for name, service in services.items():
        dependencies[name] = service.get("depends_on", [])
        for dep in dependencies[name]:
            profiles = services.get(dep, {}).get("profiles")
            if dep not in services or (profiles and profiles != service.get("profiles")):
                raise ValueError(f"{name}: invalid dependency {dep}")

        build = service.get("build")
        if build is None:
            continue
        # The optional Qwen TTS image is built from an external checkout.
        if name == "tts" and build["context"].startswith("${VLLM_OMNI_DIR:-"):
            continue
        context = (HERE / build["context"]).resolve()
        dockerfile = (context / build.get("dockerfile", "Dockerfile")).resolve()
        if not context.is_relative_to(ROOT) or not context.is_dir():
            raise ValueError(f"{name}: invalid build context {context}")
        if not dockerfile.is_relative_to(ROOT) or not dockerfile.is_file():
            raise ValueError(f"{name}: missing Dockerfile {dockerfile}")
    TopologicalSorter(dependencies).prepare()  # also reject dependency cycles

    for arg in services["cored"]["command"]:
        flag = arg.partition("=")[0]
        if not flag.startswith("--") or flag[2:] not in flags:
            raise ValueError(f"unknown cored flag {flag}")


class ComposeTests(unittest.TestCase):
    def default(self, expression, key):
        """Check a simple ${KEY:-default} against the example, when specified."""
        prefix = "${" + key + ":-"
        self.assertTrue(expression.startswith(prefix) and expression.endswith("}"), key)
        value = expression[len(prefix):-1]
        if key in self.example:
            self.assertEqual(value, self.example[key], key)
        return value

    def port(self, service, key):
        return self.default(self.args[service]["--port"], key)

    def passthrough(self, key, services, consumer):
        self.assertIn(key, self.example)
        self.assertIn(f'os.Getenv("{key}")', self.app)
        self.assertIn(f'os.environ.get("{key}")', (ROOT / consumer).read_text())
        for service in services:
            self.assertEqual(self.env[service][key], "${" + key + ":-}", service)

    def check_stack(self, manifest, template, profiles, workers, placeholders=()):
        self.config = yaml.safe_load((HERE / manifest).read_text())
        self.services = services = self.config["services"]
        lines = (HERE / template).read_text().splitlines()
        self.example = assignments(line.partition("#")[0].strip() for line in lines)
        self.app = (ROOT / "app/app.go").read_text()
        flags = set(re.findall(r'\bflag\.(?:String|Int|Bool)\(\s*"([\w-]+)"', self.app))
        check_manifest(self.config, self.example, flags, placeholders)
        self.assertEqual({name: s.get("profiles", []) for name, s in services.items()}, profiles)
        for name, service in services.items():
            self.assertEqual(service["network_mode"], "host", name)  # loopback dial targets
        self.env = {n: assignments(s.get("environment", [])) for n, s in services.items()}
        self.args = {n: assignments(s.get("command", [])) for n, s in services.items()}
        self.core = self.args["cored"]
        self.passthrough("MYNAH_WORKER_BIND", ["cored", "tts-edge", *workers],
                         "workers/worker_bind.py")
        self.assertEqual(services["cored"]["working_dir"], "/app")
        self.assertIn("../../tls:/app/tls:ro", services["cored"]["volumes"])
        port = self.default(self.env["tts-edge"]["TTS_EDGE_PORT"], "TTS_PORT")
        self.assertEqual(self.default(self.core["--tts"], "TTS_URL"), f"http://127.0.0.1:{port}")

    def test_dev(self):
        self.check_stack("docker-compose.yml", ".env.example", {
            "cored": [], "tts-edge": [], "flashhead": [], "turn": [],
            "avatar": ["wav2lipls"], "avatartrain": ["avatartrain"],
        }, ["avatar", "flashhead", "turn"])
        self.assertCountEqual(self.services["cored"]["depends_on"], ["turn", "tts-edge"])
        self.assertNotIn("--db", self.core)  # no admin upload routes in dev
        init = (HERE / "init-dev-tls.sh").read_text()
        for flag, key, filename in [
            ("--tls-cert", "CORED_TLS_CERT", "cored.crt"),
            ("--tls-key", "CORED_TLS_KEY", "cored.key"),
        ]:
            self.assertIn(f"/{filename}", init)
            self.assertEqual(self.default(self.core[flag], key), f"tls/{filename}")
        for flag, key, worker, port in [
            ("--worker", "AVATAR_ADDR", "flashhead", "FLASHHEAD_PORT"),
            ("--turn-detector", "TURN_ADDR", "turn", "TURN_PORT"),
        ]:
            address = "127.0.0.1:" + self.port(worker, port)
            self.assertEqual(self.default(self.core[flag], key), address)
        self.default(self.core["--asr"], "ASR_ADDR")
        self.port("avatar", "AVATAR_PORT")
        self.port("avatartrain", "AVATARTRAIN_PORT")

    def test_full(self):
        self.check_stack("docker-compose.full.yml", ".env.prod.example", {
            "cored": [], "tts-edge": [], "musetalk": [], "musetalk2": [], "avatartrain": [],
            "asr": [], "postgres": ["db"], "tts": ["qwen-tts"], "redis": ["redis"],
        }, ["musetalk", "musetalk2", "asr"], {"POSTGRES_PASSWORD", "QWEN_RT_KEY"})
        cert = self.default(self.core["--tls-cert"], "CORED_TLS_CERT")
        self.assertEqual(cert, "tls/server.fullchain.crt")
        self.assertEqual(self.default(self.core["--tls-key"], "CORED_TLS_KEY"), "tls/server.key")
        self.assertTrue(self.core["--db"])
        self.assertEqual(self.args["tts"]["--port"], self.env["tts-edge"]["TTS_EDGE_PORT"])
        asr = self.port("asr", "ASR_PORT")
        self.assertEqual(self.default(self.core["--asr"], "ASR_ADDR"), "127.0.0.1:" + asr)
        pool = self.default(self.core["--worker-pool"], "WORKER_POOL")
        host, ports = pool.split(":")
        self.assertEqual(host, "127.0.0.1")
        low, high = map(int, ports.split("-"))
        for worker in ("musetalk", "musetalk2"):
            self.assertIn(int(self.port(worker, worker.upper() + "_PORT")), range(low, high + 1))

        self.check_bake_root()
        self.check_uploads()

    def check_bake_root(self):
        services = ["cored", "musetalk", "musetalk2"]
        self.passthrough("MYNAH_MUSETALK_BAKE_ROOT", services, "workers/avatar/bake_paths.py")
        for service in services:
            fallback = "AVATAR_BAKES_DIR" if service == "cored" else "MUSETALK_AVATAR_DIR"
            mode = "" if service == "cored" else ":ro"
            path = "${MYNAH_MUSETALK_BAKE_ROOT:-${" + fallback + ":?}}"
            # Ignore the human-readable error after :? on either side of the bind.
            mounts = [re.sub(r":\?[^}]*", ":?", m) for m in self.services[service]["volumes"]]
            self.assertIn(f"{path}:{path}{mode}", mounts, service)

    def check_uploads(self):
        self.assertIn("avatar-uploads", self.config["volumes"])
        self.assertIn("avatar-uploads:/app/uploads", self.services["cored"]["volumes"])
        self.assertIn("avatar-uploads:/app/uploads:ro", self.services["avatartrain"]["volumes"])
        self.port("avatartrain", "IDLEBAKE_PORT")
        endpoint = "http://127.0.0.1:" + self.args["avatartrain"]["--port"]
        core = self.env["cored"]
        for handler, address, upload in [
            ("training", "PL_AVATAR_TRAIN_HTTP", "PL_TRAIN_UPLOAD_DIR"),
            ("motion", "PL_MOTION_EXTRACT_HTTP", "PL_MOTION_UPLOAD_DIR"),
            ("avatarbake", "PL_AVATAR_BAKE_HTTP", None),
        ]:
            source = (ROOT / "internal" / handler / "handlers.go").read_text()
            self.assertIn(f'os.Getenv("{address}")', source)
            self.assertEqual(core[address], endpoint, address)
            if upload:
                self.assertIn(f'os.Getenv("{upload}")', source)
                self.assertEqual(core[upload], f"/app/uploads/{handler}", upload)


class SelfTests(unittest.TestCase):
    def reject(self, error, **change):
        cored = {"command": ["--listen=:80"], **change}
        with self.assertRaisesRegex(ValueError, error):
            check_manifest({"services": {"cored": cored}}, {}, {"listen"})

    def test_missing_nested_variable(self):
        self.reject("missing required variable.*INNER", environment=["A=${OUTER:-${INNER:?required}}"])

    def test_unknown_flag(self):
        self.reject("unknown cored flag", command=["--typo=1"])

    def test_missing_dockerfile(self):
        self.reject("missing Dockerfile", build={"context": ".", "dockerfile": "missing.Dockerfile"})

    def test_invalid_dependency(self):
        self.reject("invalid dependency", depends_on=["missing"])


if __name__ == "__main__":
    if sys.argv[1:] == ["--self-test"]:
        sys.argv[1:] = ["SelfTests"]
    unittest.main(verbosity=2)
