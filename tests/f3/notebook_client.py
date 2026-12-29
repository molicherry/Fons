"""External transport and database observations for the independent consumer."""

from concurrent.futures import ThreadPoolExecutor
import contextlib
import json
import os
from pathlib import Path
import secrets
import select
import sqlite3
import subprocess
import urllib.error
import urllib.request

from notebook_build import require

PUT = "example.transform.put"
GET = "example.workspace.get"
PREFIX = "/api/fons/v1/"
COMMAND = "commands/" + PUT


def entry(key, text, revision=0):
    return dict(record_id=key, text=text, expected_revision=str(revision))


def target(key):
    return dict(record_id=key)


def record(key, text, revision):
    return dict(record_id=key, text=text, revision=str(revision))


@contextlib.contextmanager
def snapshot(db):
    # Inspect only a stopped, self-contained slot. Do not repair sidecars.
    require(not Path(str(db) + "-wal").exists(), "unexpected open WAL")
    with contextlib.closing(sqlite3.connect(db.as_uri() + "?mode=ro&immutable=1", uri=True)) as cx:
        require(cx.execute("PRAGMA integrity_check").fetchall() == [("ok",)], "integrity")
        require(not cx.execute("PRAGMA foreign_key_check").fetchall(), "foreign keys")
        yield cx


def state(db):
    with snapshot(db) as cx:
        def rows(sql):
            return cx.execute(sql).fetchall()

        result = {
            "records": rows("SELECT item,revision,body FROM notebook_entries ORDER BY item,revision"),
            "catalog": rows("SELECT * FROM catalog_labels ORDER BY name"),
            "contracts": rows("SELECT owner,migration_id,checksum,state FROM schema_migrations ORDER BY owner,migration_id"),
            "receipts": rows("SELECT command_id,operation_id,window_epoch,request_digest,target_scope_json,"
                             "result_json,issued_at,retain_until FROM fons_command_receipts ORDER BY command_id,operation_id"),
            "windows": rows("SELECT command_id,window_epoch,retry_window_ms FROM fons_idempotency_windows ORDER BY command_id"),
            "releases": rows("SELECT module_id,release,revision FROM module_selections ORDER BY module_id"),
            "status": rows("SELECT module_id,state FROM module_observations ORDER BY module_id"),
            "epoch": rows("SELECT host_epoch FROM fons_ownership")[0][0],
        }
        require(result["status"] == [("catalog", "stopped"), ("notes", "stopped")], "incomplete drain")
        require(result["catalog"] == [("todo", "Next")] and len(result["windows"]) == 3, "owner state")
        require(all(x[2] == 3600000 for x in result["windows"]) and
                all(x[7] - x[6] == 3600000 for x in result["receipts"]), "retry policy")
        return result


def credentials():
    return {"NOTEBOOK_EDITOR": secrets.token_hex(32), "NOTEBOOK_READER": secrets.token_hex(32)}


class Book:
    def __init__(self, binary, db, *, create=False, upgrade=None, web=None, refuse=None, idle_report=False):
        self.keys = credentials()
        self.db = db
        db.parent.mkdir(exist_ok=True, mode=0o700)
        cmd = [binary, "-db", db]
        if create:
            cmd.append("-create")
        if upgrade:
            cmd.extend(("-upgrade-from", upgrade))
        env = dict(self.keys, GOMAXPROCS="4", PATH=os.environ["PATH"])
        if os.name == "nt":
            # Keep Windows loader and temporary-directory settings, without
            # inheriting unrelated credentials from the calling process.
            env.update({k: os.environ[k] for k in ("SYSTEMROOT", "TEMP", "TMP") if k in os.environ})
        if idle_report:
            require(not web and not refuse, "idle observation needs a live headless consumer")
            env["NOTEBOOK_IDLE_REPORT"] = "1"
        if web:
            env["NOTEBOOK_WEB"] = json.dumps(web)
        if refuse:
            result = subprocess.run(cmd, cwd=db.parent, env=env, capture_output=True, timeout=35)
            require(result.returncode == 1 and not result.stdout and result.stderr.split()[:1] == [refuse.encode()],
                    "expected " + refuse + " on " + db.parent.name + ", got " + str(result.stderr[:100]))
            return
        self.proc = subprocess.Popen(cmd, cwd=db.parent, env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                                     stderr=subprocess.PIPE)
        # Windows select() accepts sockets only. A single bounded read can
        # wait on a pipe while the calling thread enforces the same deadline.
        self.reader = ThreadPoolExecutor(max_workers=1) if os.name == "nt" else None
        try:
            self.info = self.receive(35)
            require(self.info.get("ready") and bool(self.info.get("url")) == bool(web), "unexpected features")
        except BaseException:
            self.stop(crash=True)
            raise

    def receive(self, seconds=8):
        if self.reader is not None:
            line = self.reader.submit(self.proc.stdout.readline, 128 << 10).result(timeout=seconds)
        else:
            require(select.select([self.proc.stdout], [], [], seconds)[0], "consumer response timeout")
            line = self.proc.stdout.readline(128 << 10)
        if not line:
            self.proc.wait(timeout=3)
            raise ValueError("consumer failed: " + self.proc.stderr.read(100).decode())
        return json.loads(line)

    def send(self, action, name="", data=None, op="", reader=False, deny=None, key=None):
        token = key if key is not None else self.keys["NOTEBOOK_READER" if reader else "NOTEBOOK_EDITOR"]
        body = dict(action=action, name=name, token=token, operation_id=op, data=data)
        self.proc.stdin.write(json.dumps(body).encode() + b"\n")
        self.proc.stdin.flush()
        reply = self.receive()
        if deny:
            require(set(reply) == {"error"} and reply["error"]["code"] == deny and
                    len(reply["error"]["request_id"]) == 32, "denial " + deny)
            return
        require(set(reply) == {"value"}, "request " + action + " " + reply.get("error", {}).get("code", ""))
        return reply["value"]

    def query(self, record_id, **kwargs):
        return self.send("query", GET, target(record_id), **kwargs)

    def write(self, data, name=PUT):
        op = self.send("new", name, data)
        result = self.send("invoke", name, data, op)
        require(result["operation_id"] == op and result["outcome"] == "succeeded" and
                result["result_contract"] == name+"@1.0.0", "receipt")
        return result

    def stop(self, crash=False):
        if self.proc.poll() is None:
            if crash:
                self.proc.kill()
            else:
                self.proc.stdin.close()
            try:
                self.proc.wait(timeout=10)
            finally:
                if self.proc.poll() is None:
                    self.proc.kill()
                    self.proc.wait(timeout=3)
        if self.reader is not None:
            self.reader.shutdown()
        for stream in (self.proc.stdin, self.proc.stdout, self.proc.stderr):
            stream.close()
        require(crash or self.proc.returncode == 0, "unclean shutdown")

    def __enter__(self):
        return self

    def __exit__(self, typ, *_):
        self.stop(crash=typ is not None)

    def http(self, grant, path, data=None, status=200):
        url = self.info["url"]
        req = urllib.request.Request(url + PREFIX + path, headers={
            "Authorization": "Bearer " + grant["token"], "Origin": url, "Content-Type": "application/json"},
            data=None if data is None else json.dumps(data).encode())
        try:
            reply = urllib.request.build_opener(urllib.request.ProxyHandler({})).open(req, timeout=8)
        except urllib.error.HTTPError as err:
            reply = err
        with reply:
            result = json.loads(reply.read(262145))
            require(reply.status == status, "HTTP " + str(reply.status) + " " + path.split("/")[0])
            if status != 200:
                require("error" in result and "result" not in result and "data" not in result, "error disclosure")
            return result
