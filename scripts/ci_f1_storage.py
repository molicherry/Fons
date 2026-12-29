"""Record a separate Linux sync probe. Never select a volume by its timings."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time


def observe(parent):
    filesystem = subprocess.check_output(["findmnt", "-n", "-o", "FSTYPE", "-T", parent], text=True).strip()
    if filesystem not in {"ext4", "xfs", "overlay"}:
        raise ValueError("expected local disk storage")
    samples = []
    with tempfile.TemporaryFile(dir=parent, buffering=0) as f:
        block = bytes(4096)
        for _ in range(64):
            start = time.perf_counter_ns()
            if f.write(block) != len(block):
                raise OSError("short probe write")
            os.fdatasync(f.fileno())
            samples.append(time.perf_counter_ns() - start)
    return dict(filesystem=filesystem, separate_from_root=parent.stat().st_dev != Path("/").stat().st_dev,
                append_bytes=len(block), append_and_fdatasync_ns=samples)


if __name__ == "__main__":
    parent = Path(sys.argv[1])
    print(json.dumps(dict(schema="fons.f1-storage/v1", selected=observe(parent))))
