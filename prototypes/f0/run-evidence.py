#!/usr/bin/env python3
"""Run disposable Linux F0 experiments into a new evidence directory.

Use --require-linux for the Linux gate. The global result remains blocked until
native Windows arm64 evidence closes F0-E04. Existing output is never replaced.
"""
from __future__ import annotations

import argparse
import importlib.util
import json
import os
import pathlib
import platform
import shutil
import signal
import subprocess
import sys
import tempfile
import time

HERE = pathlib.Path(__file__).resolve().parent
REPO = HERE.parents[1]
_spec = importlib.util.spec_from_file_location("f0_coverage", HERE / "coverage.py")
coverage = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(coverage)
DEFAULT_DSN = "postgres://postgres:f0proto@127.0.0.1:55432/fons?sslmode=disable"


def output_directory(requested=None):
    if requested is None:
        return pathlib.Path(tempfile.mkdtemp(prefix="fons-f0-")).resolve()
    return pathlib.Path(requested).expanduser().resolve()


def git(*args):
    return subprocess.run(["git", *args], cwd=REPO, check=True, text=True, stdout=subprocess.PIPE).stdout.strip()


def file_identities(paths):
    return {path.relative_to(REPO).as_posix(): {"bytes": path.stat().st_size, "sha256": coverage.sha256_file(path)} for path in paths}


def environment():
    result = {"os": platform.system(), "machine": platform.machine(), "platform": platform.platform(),
              "python": sys.version, "cpu_count": os.cpu_count(), "cpu_affinity_count": len(os.sched_getaffinity(0)) if hasattr(os, "sched_getaffinity") else None}
    for path, field in [("/proc/cpuinfo", "cpu_info"), ("/proc/meminfo", "memory_info"), ("/etc/os-release", "os_release")]:
        if pathlib.Path(path).exists():
            text = pathlib.Path(path).read_text()
            if field == "cpu_info":
                text = "\n".join(line for line in text.splitlines() if line.startswith(("model name", "Hardware", "vendor_id")))
            result[field] = text
    limits = {}
    for filename in ("cpu.max", "memory.max", "memory.high", "pids.max"):
        path = pathlib.Path("/sys/fs/cgroup") / filename
        if path.exists():
            limits[filename] = path.read_text().strip()
    result["cgroup_limits"] = limits
    return result


class Runner:
    def __init__(self, output, env, timeout):
        self.output, self.env, self.timeout = output, env, timeout
        self.commands = []
        (output / "logs").mkdir()

    def run(self, identifier, argv, cwd=HERE, env=None, needs=(), display=None):
        log_path = self.output / "logs" / (identifier + ".log")
        previous = {item["id"]: item for item in self.commands}
        missing = [item for item in needs if previous.get(item, {}).get("status") != "passed"]
        started = time.monotonic()
        record = {"id": identifier, "argv": display or [str(arg) for arg in argv], "cwd": str(cwd),
                  "started_at": coverage.stamp(), "log": log_path.relative_to(self.output).as_posix(), "exit_code": None}
        self.commands.append(record)
        with log_path.open("w", encoding="utf-8") as log:
            if missing:
                record.update(status="not-run", reason="required commands did not pass: " + ", ".join(missing))
                log.write(record["reason"] + "\n")
            else:
                print("running " + identifier, flush=True)
                process = None
                try:
                    process = subprocess.Popen([str(arg) for arg in argv], cwd=cwd, env={**self.env, **(env or {})}, stdout=log, stderr=subprocess.STDOUT, start_new_session=True)
                    record["exit_code"] = process.wait(timeout=self.timeout)
                    record["status"] = "passed" if record["exit_code"] == 0 else "failed"
                except FileNotFoundError as error:
                    record.update(status="blocked", reason=str(error))
                    log.write(str(error) + "\n")
                except subprocess.TimeoutExpired:
                    os.killpg(process.pid, signal.SIGTERM)
                    try:
                        process.wait(timeout=3)
                    except subprocess.TimeoutExpired:
                        os.killpg(process.pid, signal.SIGKILL)
                        process.wait()
                    record.update(status="failed", exit_code=process.returncode, reason="command exceeded timeout_seconds=" + str(self.timeout))
                    log.write(record["reason"] + "\n")
                except OSError as error:
                    record.update(status="failed", reason=str(error))
                    log.write(str(error) + "\n")
        record.update(finished_at=coverage.stamp(), elapsed_seconds=round(time.monotonic() - started, 6))
        record["log_sha256"] = coverage.sha256_file(log_path)
        print(identifier + ": " + record["status"], flush=True)
        return record

    def version(self, identifier, argv, cwd=HERE):
        record = self.run("version-" + identifier, argv, cwd=cwd)
        return {"status": record["status"], "value": (self.output / record["log"]).read_text().strip()}


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--out", type=pathlib.Path, help="new or empty output directory; omitted: retain a fresh system temporary directory")
    parser.add_argument("--go", default=os.environ.get("FONS_GO", "go"), help="Go 1.26.0 compiler path, or set FONS_GO")
    parser.add_argument("--pnpm", default="pnpm")
    parser.add_argument("--node", default="node")
    parser.add_argument("--dsn", default=os.environ.get("F0_PG_DSN", DEFAULT_DSN), help="disposable PostgreSQL fixture, also exported as F0_PG_DSN")
    parser.add_argument("--base", default="02f6259", help="pre-change Git commit identifying the reviewed baseline")
    parser.add_argument("--timeout", type=float, default=600, help="maximum seconds for each subprocess")
    parser.add_argument("--native-report", type=pathlib.Path, help="copy original native Windows arm64 report into this run; never infer it from Linux")
    parser.add_argument("--amd64-only", action="store_true", help="run all Linux cases without an ARM64 build")
    parser.add_argument("--require-linux", action="store_true")
    parser.add_argument("--require-native", action="store_true")
    args = parser.parse_args(argv)
    if platform.system() != "Linux":
        parser.error("this entry point runs Linux experiments; use the native PowerShell probe on Windows arm64")
    if args.amd64_only and (args.native_report or args.require_native or platform.machine().lower() != "x86_64"):
        parser.error("--amd64-only needs native Linux x86_64 without a Windows report or native gate")
    if args.timeout <= 0:
        parser.error("--timeout must be positive")
    output = output_directory(args.out)
    if output.exists() and (not output.is_dir() or any(output.iterdir())):
        parser.error("--out must be new or empty; choose a fresh directory to preserve prior evidence")
    if output == REPO or output in HERE.parents or output == HERE:
        parser.error("--out cannot replace a source directory")
    try:
        base = git("rev-parse", "--verify", args.base + "^{commit}")
        head = git("rev-parse", "HEAD")
        registry = coverage.validate_registry(json.loads((HERE / "acceptance-cases.json").read_text()))
        if args.amd64_only:
            registry = coverage.amd64_registry(registry)
        before = coverage.source_snapshot(REPO, [output])
    except (subprocess.CalledProcessError, OSError, ValueError) as error:
        parser.error(str(error))
    output.mkdir(parents=True, exist_ok=True)
    print("evidence output: " + str(output), flush=True)
    (output / "bin").mkdir()
    env = dict(os.environ)
    go_path = shutil.which(args.go) or args.go
    env["PATH"] = str(pathlib.Path(go_path).resolve().parent) + os.pathsep + env.get("PATH", "")
    env["GOTOOLCHAIN"] = "local"
    env["F0_PG_DSN"] = args.dsn
    env["FONS_F0_PG_DSN"] = args.dsn
    runner = Runner(output, env, args.timeout)
    manifest = {"version": 1, "started_at": coverage.stamp(), "command": [sys.executable, str(HERE / "run-evidence.py"), "--out", str(output), "--base", base],
                "registry_sha256": coverage.object_digest(registry), "environment": environment(),
                "configuration": {key: env.get(key) for key in ("GOTOOLCHAIN", "GOCACHE", "GOPATH", "CHROME_BIN", "CHROME", "PLAYWRIGHT_BROWSERS_PATH")},
                "provenance": {"base_sha": base, "head_sha": head, "working_tree_status": git("status", "--porcelain"), "source_before": before,
                               "specification": file_identities([REPO / "docs/acceptance-spec.md", REPO / "docs/acceptance-spec.zh-CN.md", REPO / "docs/contracts/processor-v1.schema.json"]),
                               "locks": file_identities([HERE / "go.mod", HERE / "go.sum", HERE / "p3-react/pnpm-lock.yaml", HERE / "requirements.txt"])} }
    if args.amd64_only:
        manifest["command"].append("--amd64-only")
        manifest["scope"] = registry["scope"]
    versions = {}
    versions["go"] = runner.version("go", [go_path, "version"])
    versions["go-env"] = runner.version("go-env", [go_path, "env", "GOVERSION", "GOOS", "GOARCH", "GOTOOLCHAIN"])
    versions["node"] = runner.version("node", [args.node, "--version"])
    versions["pnpm"] = runner.version("pnpm", [args.pnpm, "--version"], cwd=HERE / "p3-react")
    versions["jsonschema"] = runner.version("jsonschema", [sys.executable, "-c", "from importlib.metadata import version; v=version('jsonschema'); print(v); assert v == '4.26.0', 'install prototypes/f0/requirements.txt'"])
    manifest["environment"]["versions"] = versions
    runner.run("evidence-tests", [sys.executable, "-m", "unittest", "discover", "-s", ".", "-p", "*_test.py"], needs=["version-jsonschema"])
    runner.run("schema-tests", [sys.executable, "p2-processor/schema_check_test.py"], needs=["version-jsonschema"])
    wasm = output / "bin/processor.wasm"
    runner.run("guest-build", [go_path, "build", "-o", wasm, "./p2-processor/guest"], env={"GOOS": "wasip1", "GOARCH": "wasm"}, needs=["version-go"])
    runner.run("go-tests", [go_path, "test", "-count=1", "./..."], needs=["version-go"])
    p1_args = [go_path, "run", "./p1-ownership", "-dsn", args.dsn, "-out", output / "p1-ownership.json"]
    runner.run("p1", p1_args, needs=["version-go"], display=[str(part) if part != args.dsn else "${F0_PG_DSN}" for part in p1_args])
    runner.run("p2", [go_path, "run", "./p2-processor", "-wasm", wasm, "-out", output / "p2-processor.json", "-database-dsn-env", "F0_PG_DSN"], needs=["guest-build"])
    runner.run("p2-schema", [sys.executable, "p2-processor/schema-check.py", "--dir", output / "p2-envelopes", "--out", output / "p2-schema.json"], needs=["version-jsonschema"])
    runner.run("p4-linux", [go_path, "run", "./p4-windows-arm64/smoke", "-wasm", wasm, "-out", output / "p4-windows-arm64-linux.json", "-minimum-os-candidate", "Linux probe only", "-os-description", platform.platform()], needs=["guest-build"])
    if not args.amd64_only:
        runner.run("p4-windows-arm64-build", [go_path, "build", "-o", output / "bin/p4-windows-arm64.exe", "./p4-windows-arm64/smoke"], env={"GOOS": "windows", "GOARCH": "arm64", "CGO_ENABLED": "0"}, needs=["version-go"])
    p3 = HERE / "p3-react"
    runner.run("p3-install", [args.pnpm, "install", "--frozen-lockfile"], cwd=p3, needs=["version-pnpm", "version-node"])
    runner.run("p3-tests", [args.pnpm, "test"], cwd=p3, needs=["p3-install"])
    runner.run("p3-build", [args.pnpm, "build"], cwd=p3, needs=["p3-install"])
    runner.run("p3-browser", [args.node, "verify.mjs", "--out", output / "p3-react.json"], cwd=p3, needs=["p3-build"])
    if args.native_report:
        shutil.copyfile(args.native_report.resolve(), output / registry["native"]["report"])
        manifest["native_report_origin"] = str(args.native_report.resolve())
    manifest["commands"] = runner.commands
    manifest["finished_at"] = coverage.stamp()
    manifest["provenance"]["source_after"] = coverage.source_snapshot(REPO, [output])
    artifact_index = p3 / "artifacts/index.json"
    if artifact_index.is_file():
        index = json.loads(artifact_index.read_text())
        manifest["built_web_artifacts"] = {"index_sha256": coverage.sha256_file(artifact_index), "release": index.get("release"), "files": index.get("files", {}), "graph": index.get("graph", [])}
    manifest["artifacts"] = coverage.artifacts_snapshot(output)
    (output / "run.json").write_text(json.dumps(manifest, ensure_ascii=False, indent=2) + "\n")
    result = coverage.build_coverage(output, REPO, registry)
    (output / "coverage.json").write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n")
    for group in result["experiments"]:
        print(group["id"] + ": " + group["status"])
    print("linux=" + result["linux_status"] + " global=" + result["verdict"] + " evidence=" + str(output))
    return coverage.result_exit_code(result, args.require_linux, args.require_native)


if __name__ == "__main__":
    sys.exit(main())
