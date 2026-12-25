"""Record PostgreSQL restarts and interrupted commits on private Linux amd64 services."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import runpy
import subprocess


ROOT = Path(__file__).resolve().parents[2]
review = runpy.run_path(str(ROOT / "tests/f3/review_diagnostics.py"))
require = review["require"]


def digest(path):
    with path.open("rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--host", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    dest, host = args.out.resolve(), args.host.resolve(strict=True)
    require(platform.system() == "Linux" and platform.machine() == "x86_64" and os.geteuid() != 0
            and not dest.is_relative_to(ROOT) and not dest.exists(), "expected Linux amd64, a non-root account and a new external file")
    pg = Path(os.environ["FONS_TEST_POSTGRES_BIN"]).resolve(strict=True)
    # Debian can use a single executable for redis-server and redis-check-rdb.
    # The executable selects its mode from argv[0]. Hash the bytes through
    # the link but keep the server name for both --version and the fixture.
    redis = Path(os.environ["FONS_TEST_REDIS_SERVER"]).absolute()
    require(redis.is_file() and os.access(redis, os.X_OK), "expected an executable Redis server")
    os.chdir(ROOT)
    env = {k: v for k, v in os.environ.items() if not k.startswith(("FONS_", "PG"))}
    env.update(GOMAXPROCS="4", GOTOOLCHAIN="local", FONS_F2_ACCEPT="1", FONS_F3_HOST=str(host),
               FONS_TEST_POSTGRES_BIN=str(pg), FONS_TEST_REDIS_SERVER=str(redis))

    def command(*argv):
        return subprocess.check_output(argv, env=env, text=True).strip()

    require(command("go", "version") == "go version go1.26.0 linux/amd64", "Go toolchain")
    require(not command("git", "status", "--porcelain", "--", "cmd", "internal", "go.mod", "go.sum", "tests/f3"),
            "use a clean source tree")
    version = command(pg / "postgres", "--version")
    redis_version = command(redis, "--version")
    require(version.split()[2] == "17.12" and " v=8.0.2 " in redis_version, "service versions")
    commit = command("git", "rev-parse", "HEAD")
    binaries = {name: digest(path) for name, path in
                [("host", host), ("postgres", pg / "postgres"), ("initdb", pg / "initdb"), ("redis", redis)]}
    cmd = ["go", "test", "-race", "-json", "-count=2", "-timeout=4m", "-tags",
           "fons_data,fons_web,fons_recovery,fons_media", "-run", "^TestRecoveryPostgresCrash$", "./internal/workspace"]
    run = subprocess.run(cmd, env=env, stdout=subprocess.PIPE, timeout=360)
    events = [json.loads(line) for line in run.stdout.splitlines()]
    if run.returncode:
        for event in events:
            if "redis-server failed" in event.get("Output", ""):
                print("Check that FONS_TEST_REDIS_SERVER invokes the server with its original name")
            if event["Action"] == "fail":
                print("Failed", event.get("Test", event.get("Package")))
        raise SystemExit(run.returncode)
    observations = []
    passed = []
    for event in events:
        require(event["Action"] not in ("skip", "fail"), "failed or skipped test")
        if event["Action"] == "pass" and "Test" in event:
            passed.append(event["Test"])
        if event["Action"] == "output" and "A11 cluster " in event["Output"]:
            result = event["Output"].strip().split("A11 cluster ", 1)[1]
            observations.append(dict(time=event["Time"], test=event["Test"], result=result))
    result = dict(schema="fons.postgres-restart/v2", commit=commit, command=cmd, postgres=version,
                  redis=redis_version, binaries=binaries, started_at=events[0]["Time"], finished_at=events[-1]["Time"],
                  log_sha256=hashlib.sha256(run.stdout).hexdigest(), observations=observations, passed=passed)
    review["restart"](result, commit, binaries["host"], binaries["redis"])
    with dest.open("x", encoding="utf-8") as f:
        json.dump(result, f, indent=2)
        f.write("\n")


if __name__ == "__main__":
    main()
