"""Common process adapters. Never include pipe inputs or user configuration in reports."""

from contextlib import contextmanager
import hashlib
import json
import os
from pathlib import Path
import queue
import secrets
import subprocess
import sys
import threading

HERE = Path(__file__).resolve().parent
ROOT = HERE.parent
OS = "windows" if os.name == "nt" else "linux"
EXE = ".exe" if os.name == "nt" else ""
CMD = "example.transform.put"
GET = "example.workspace.get"


def require(ok, message):
    if not ok:
        raise AssertionError(message)


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def command(args, cwd, *, input=None, fail=False, env=None, timeout=360, secret=False):
    proc = subprocess.run(args, cwd=cwd, input=input, capture_output=True, timeout=timeout, env=env)
    if bool(proc.returncode) != fail:
        details = "" if secret else proc.stderr.decode(errors="replace")[-700:]
        raise AssertionError(f"{Path(args[0]).name} {args[1:2]} returned {proc.returncode} {details}")
    return proc.stdout


def developer(kit, cwd, *args, **kwargs):
    data = command([kit / "bin" / ("fons" + EXE), *args], cwd, **kwargs)
    if not kwargs.get("fail") and args[0] != "test":
        return json.loads(data)


def credentials():
    return dict(os.environ, FONS_EDITOR_TOKEN=secrets.token_hex(32), FONS_READER_TOKEN=secrets.token_hex(32))


class Pipe:
    def __init__(self, proc):
        self.proc = proc
        self.queue = queue.Queue(maxsize=64)
        self.reader = threading.Thread(target=self.pump, daemon=True)
        self.reader.start()
        self.ready = self.receive(timeout=120)
        require(self.ready["ready"], "application did not start")

    def pump(self):
        for line in self.proc.stdout:
            self.queue.put(line)
        self.queue.put(None)

    def receive(self, timeout=15):
        try:
            raw = self.queue.get(timeout=timeout)
        except queue.Empty:
            raise TimeoutError("application pipe")
        require(raw is not None and 0 < len(raw) <= 65536, "truncated application response")
        return json.loads(raw)

    def send(self, action, name="", data=None, token="", op="", error=None):
        request = dict(action=action, name=name, data=data or {}, token=token, operation_id=op)
        self.proc.stdin.write(json.dumps(request).encode() + b"\n")
        self.proc.stdin.flush()
        response = self.receive()
        require(response.get("error") == error, f"{action} expected {error} got {response.get('error')}")
        if not error:
            return response["value"]

    def write(self, data, token="", name=CMD):
        operation = self.send("new", name, data, token)
        result = self.send("invoke", name, data, token, operation)
        require(result["operation_id"] == operation and result["outcome"] == "succeeded", "write receipt")
        require(self.send("invoke", name, data, token, operation) == result, "idempotent replay")
        return result


@contextmanager
def service(args, cwd, env):
    with subprocess.Popen(args, cwd=cwd, env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                          stderr=subprocess.PIPE) as proc:
        try:
            client = Pipe(proc)
            yield client
            proc.stdin.close()
            require(proc.wait(timeout=20) == 0, "shutdown")
            client.reader.join(timeout=2)
            require(not client.reader.is_alive() and client.queue.get(timeout=1) is None, "unexpected output")
            require(not proc.stderr.read(), "unexpected runtime diagnostics")
        finally:
            if not proc.stdin.closed:
                proc.stdin.close()
            if proc.poll() is None:
                try:
                    proc.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait(timeout=10)


def host_binaries(folder):
    pinned = ROOT / "docs/evidence/f4/amd64-review-20261229"
    targets = ["windows"] if OS == "windows" else ["debian", "ubuntu"]
    checks = [json.loads((pinned / (t + ".json")).read_bytes())["default"]["sha256"] for t in targets]
    for name, tags in (("base", []), ("processors", ["-tags=fons_wasm"])):
        binary = folder / (name + EXE)
        command(["go", "build", *tags, "-trimpath", "-buildvcs=false", "-ldflags=-s -w", "-o", binary, "./cmd/fons"], ROOT)
        if name == "base":
            require(sha(binary) in checks, "default Host no longer matches reviewed binary")
            baseline = dict(bytes=binary.stat().st_size, sha256=sha(binary))
    return binary, baseline


def run_processor(binary, package, pin, plugin, folder):
    # Reuse the existing F2a Host and control protocol, including shutdown.
    sys.path.insert(0, str(ROOT / "tests/f2a"))
    import native
    root = folder / "host"
    root.mkdir()
    app = native.Host(root, binary)
    install = dict(action="install", plugin_id=plugin, directory=str(package), release=pin)
    with app.running("--processors"):
        app.apply(**install)
        require(app.call("plugin", "status")["binding"]["providers"] == ["builtin.ascii"], "implicit activation")
        native.activate(app, install)
        app.apply(action="bind", mode="single", providers=[plugin], expected_revision="1")
        response = app.put(app.window() + secrets.token_hex(16), "sample", "  Mixed case  ")
        require(response["text"] == "Mixed case", "processor did not run")
    return pin


def browser_round_trip(pipe, env, browser, edited):
    # This is the same cross-transport check as the F3 external client.
    grant = pipe.send("session", token=env["FONS_EDITOR_TOKEN"])
    payload = dict(url=pipe.ready["url"], token=grant["token"], before="", after="FONS", revision=0, upgraded=edited)
    data = command(["node", ROOT / "web/notebook.mjs", "client", browser], ROOT,
                   input=json.dumps(payload).encode(), timeout=90, secret=True)
    record = pipe.send("query", GET, dict(record_id="shared"), env["FONS_READER_TOKEN"])
    require(record == dict(record_id="shared", text="FONS", revision="1"), "Web change absent from public projection")
    return json.loads(data)["chromium"]


def api_round_trip(pipe, env, kind):
    token = env["FONS_EDITOR_TOKEN"]
    reader = env["FONS_READER_TOKEN"]
    target = dict(record_id="one")
    data = dict(**target, text="  Mixed Case  ", expected_revision="0")
    if kind != "minimal":
        pipe.send("query", GET, target, error="UNAUTHENTICATED")
    receipt = pipe.write(data, token)
    op = receipt["operation_id"]
    require(pipe.send("result", CMD, target, token, op) == receipt, "receipt read")
    expected = "MIXED CASE" if kind == "web" else data["text"]
    require(pipe.send("query", GET, target, reader) == dict(**target, text=expected, revision="1"), "projection")
    if kind != "minimal":
        pipe.send("invoke", CMD, data, reader, op, error="FORBIDDEN")
        require(pipe.send("result", CMD, target, reader, op) == receipt, "authorized receipt")
        locked = pipe.write(dict(data, record_id="private"), token)
        pipe.send("query", GET, dict(record_id="private"), reader, error="FORBIDDEN")
        pipe.send("result", CMD, dict(record_id="private"), reader, locked["operation_id"], error="FORBIDDEN")
    other = pipe.send("new", CMD, data, token)
    pipe.send("invoke", CMD, data, token, other, error="CONFLICT")
    return True
