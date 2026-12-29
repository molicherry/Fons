"""Optional PostgreSQL files and fixtures for the F3 amd64 media guest."""

import hashlib
import os
from pathlib import Path
import stat
import subprocess


CASES = [("pg-" + point, "stop") for point in (
    "ack", "stage/extra", "commit/extra", "commit/primary", "facts",
    "before-bootstrap", "bootstrap-published",
)] + [("pg-" + point, "eio") for point in ("rotated", "commit/extra", "precheck/extra", "precheck/primary")]
DISK_MIB = 384
BIN = "usr/lib/postgresql/17/bin"
TIMEZONES = "usr/share/postgresql/17/timezonesets"


def fixture(directory, binary_dir):
    """Build a clean, unprivileged image source. Never open an existing database."""
    if not os.geteuid() or not os.getegid():
        raise RuntimeError("use an unprivileged test user")
    env = {k: v for k, v in os.environ.items() if not k.startswith(("FONS_", "PG"))}
    env.update(LC_ALL="C", TZ="UTC", HOME=str(directory))
    binary_dir = binary_dir.resolve()
    postgres = binary_dir / "postgres"
    initdb = binary_dir / "initdb"
    for command in (postgres, initdb):
        version = subprocess.check_output([command, "-V"], text=True, env=env)
        if version.split()[2] != "17.12":
            raise RuntimeError("PostgreSQL 17.12 required")
    share = Path(subprocess.check_output([binary_dir / "pg_config", "--sharedir"], text=True, env=env).strip())
    root = directory / "files"
    root.mkdir()
    subprocess.run([initdb, "-D", root / "pg", "--no-locale", "--encoding=UTF8", "--username=fons",
                    "--data-checksums", "--auth-local=trust", "--auth-host=reject",
                    "-c", "timezone=UTC", "-c", "log_timezone=UTC"], check=True, env=env,
                   stdout=subprocess.DEVNULL)
    # Debian 17 uses system tzdata and its packaged time zone abbreviations.
    files = {BIN + "/postgres": postgres, "usr/share/zoneinfo/UTC": Path("/usr/share/zoneinfo/UTC"),
             TIMEZONES + "/Default": share / "timezonesets" / "Default"}
    pins = {name: hashlib.sha256(path.read_bytes()).hexdigest()
            for name, path in {**files, "initdb": initdb}.items()}
    return root, files, pins


def runtime(add, files):
    # PostgreSQL verifies its module directory before accepting a connection.
    directories = {"etc", "usr/lib/postgresql/17/lib"}
    for name in files:
        directories.update(str(p) for p in Path(name).parents if str(p) != ".")
    for name in sorted(directories):
        add(name, stat.S_IFDIR | 0o755)
    uid, gid = os.geteuid(), os.getegid()
    add("etc/passwd", stat.S_IFREG | 0o444, f"postgres:x:{uid}:{gid}::/tmp:/bin/false\n".encode())
    add("etc/group", stat.S_IFREG | 0o444, f"postgres:x:{gid}:\n".encode())
    for name, path in files.items():
        add(name, stat.S_IFREG | 0o555, path.read_bytes())


def failure(point, line):
    slot = "primary" if point in ("pg-commit/extra", "pg-precheck/primary") else "extra"
    if point.startswith("pg-precheck/"):
        fields = "check", "NOT_READY", "recovery.sql-session", "after-change"
    else:
        fields = "commit", "COMMIT_UNKNOWN", "workspace.commit", "reconcile"
    if line.split() != ["F3_PG_ERROR", slot, *fields]:
        raise RuntimeError("incorrect SQL failure boundary")
    return dict(slot=slot, boundary=fields[0], result=fields[1], reason=fields[2], retry=fields[3])


def inspect(point, line):
    published = point == "pg-bootstrap-published"
    facts = published or point in ("pg-before-bootstrap", "pg-facts")
    primary = facts or point == "pg-commit/primary"
    extra = primary or point in ("pg-commit/extra", "pg-precheck/primary")
    wanted = dict(primary=primary, extra=extra, facts=facts, published=published,
                  later=point == "pg-ack", wal=True, retry=True)
    if line != "F3_SQL " + " ".join(f"{k}={str(v).lower()}" for k, v in wanted.items()):
        raise RuntimeError("incorrect post-interruption SQL state")
    return wanted
