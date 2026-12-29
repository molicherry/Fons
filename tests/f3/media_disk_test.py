"""Exercise the serial test disk with a flush already queued at the cut."""

from contextlib import contextmanager, redirect_stdout
from copy import deepcopy
import errno
import io
import json
from pathlib import Path
import socket
import struct
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import media
from media_disk import Disk, unpack
from review_diagnostics import check_canaries


CONTROL = b"test marker".ljust(4096, b"\0")


def write(n, data, offset=0, fua=False):
    return struct.pack(">IHHQQI", 0x25609513, int(fua), 1, n, offset, len(data)) + data


def flush(n):
    return struct.pack(">IHHQQI", 0x25609513, 0, 3, n, 0, 0)


END = struct.pack(">IHHQQI", 0x25609513, 0, 2, 9, 0, 0)


class ControlWrite(unittest.TestCase):
    @contextmanager
    def device(self, marker):
        with tempfile.TemporaryDirectory() as tmp, socket.socket(socket.AF_UNIX) as client, \
                Disk(Path(tmp)/"device", bytearray(8192), marker) as disk:
            client.settimeout(5)
            client.connect(str(disk.path))
            greeting, options, flags = unpack(client, ">8sQH")
            self.assertEqual((greeting, flags), (b"NBDMAGIC", 3))
            client.sendall(struct.pack(">IQII", 3, options, 1, 0))
            self.assertEqual(unpack(client, ">QH"), (8192, 13))
            yield client, disk

    def reply(self, client, n, status=0):
        self.assertEqual(unpack(client, ">IIQ"), (0x67446698, status, n))

    def test_queued_flush(self):
        # Identical requests on both disks. Without an armed control the
        # trailing flush persists the direct write before the console cut.
        data = b"x" * 4096
        requests = write(1, data, 4096) + flush(2) + write(3, CONTROL) + flush(4) + END
        for marker in (None, CONTROL):
            with self.subTest(armed=bool(marker)), self.device(marker) as (client, disk):
                client.sendall(requests)
                for n in (1, 2, 3):
                    self.reply(client, n)
                if not marker:
                    self.reply(client, 4)
            self.assertEqual(disk.live, CONTROL + data)
            self.assertEqual(disk.stable, (bytes(4096) if marker else CONTROL) + data)
            self.assertEqual(disk.flushes, 1 if marker else 2)
            self.assertEqual(disk.counts()["volatile"], bool(marker))
            self.assertEqual(disk.cut, dict(writes=2, flushes=1) if marker else None)

    def test_merged_request_needs_an_aligned_zero_block(self):
        with self.device(CONTROL) as (client, disk):
            client.sendall(write(1, b"x"*4096 + CONTROL) + flush(2) + END)
            self.reply(client, 1)
        self.assertEqual(disk.cut, dict(writes=1, flushes=0))
        self.assertEqual(disk.stable, bytes(8192))
        for at in (512, 4096):
            with self.subTest(at=at), self.assertRaisesRegex(ValueError, "guest disk"):
                with self.device(CONTROL) as (client, disk):
                    if at == 4096:
                        client.sendall(write(1, b"x"*4096, at, fua=True))
                        self.reply(client, 1)
                    client.sendall(write(2, CONTROL, at) + END)

    def test_unrelated_dirty_write_and_fua(self):
        with self.device(CONTROL) as (client, disk):
            client.sendall(write(1, b"a"*4096, 4096) + write(2, CONTROL, fua=True) + END)
            self.reply(client, 1)
            self.reply(client, 2)
        self.assertTrue(disk.counts()["volatile"])
        self.assertIsNone(disk.cut)
        self.assertEqual(disk.fua, 1)
        self.assertEqual(disk.stable, CONTROL + bytes(4096))

    def test_refused_write_cannot_trigger_a_cut(self):
        with self.device(CONTROL) as (client, disk):
            disk.fail.set()
            client.sendall(write(1, CONTROL) + flush(2) + END)
            self.reply(client, 1, errno.EIO)
            self.reply(client, 2)
        self.assertIsNone(disk.cut)
        self.assertEqual(disk.refused, 1)
        self.assertFalse(disk.counts()["volatile"])

    def test_capture_counters_on_missing_signal(self):
        pending = {}
        with tempfile.TemporaryDirectory() as tmp, self.assertRaisesRegex(RuntimeError, "console"):
            with media.observed_disk(Path(tmp)/"disk", bytearray(4096), CONTROL, pending):
                raise RuntimeError("console")
        self.assertEqual(pending, {"device": dict(writes=0, flushes=0, fua=0, refused=0,
                                                  volatile=False, canary=None)})

    def test_reject_incomplete_or_stale_marker(self):
        no_cut = dict(canary=None)
        cut = dict(canary=dict(writes=2, flushes=1), writes=2, flushes=1, volatile=True)
        report = dict(seed=no_cut, complete=True, cases=[
            dict(fault="stop", interrupt=cut, inspect=dict(no_cut)),
            dict(fault="eio", interrupt=dict(no_cut), inspect=dict(no_cut)),
        ])
        check_canaries(report)
        for path in (("seed",), ("cases", 0, "interrupt"), ("cases", 0, "inspect"),
                     ("cases", 1, "interrupt")):
            with self.subTest(path=path):
                failed = deepcopy(report)
                slot = failed
                for key in path:
                    slot = slot[key]
                del slot["canary"]
                with self.assertRaises(ValueError):
                    check_canaries(failed)
        for bad in (dict(writes=3), dict(volatile=1), dict(flushes=True),
                    dict(canary=dict(writes=2, flushes=True)), dict(canary={})):
            with self.subTest(bad=bad):
                failed = deepcopy(report)
                failed["cases"][0]["interrupt"].update(bad)
                with self.assertRaises(ValueError):
                    check_canaries(failed)
        for bad in (dict(complete=False), dict(complete=1), dict(pending={})):
            with self.subTest(bad=bad), self.assertRaises(ValueError):
                check_canaries(report | bad)

    def test_single_case_is_diagnostic_only(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            args = SimpleNamespace(out=root/"result.json", case="b:stop")
            with patch.object(media, "boot", return_value=("-", {})) as run, redirect_stdout(io.StringIO()):
                media.exercise(args, root, bytearray(), [("a", "stop"), ("b", "stop")], dict(cases=[]))
            self.assertEqual(run.call_count, 3)
            result = json.loads(args.out.read_text())
            self.assertEqual([row["point"] for row in result["cases"]], ["b"])
            self.assertFalse(result["complete"])
            self.assertNotIn("pending", result)

    def test_failed_boot_keeps_only_public_progress(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            args = SimpleNamespace(out=root/"result.json", case=None)
            completed = dict(canary=None)
            interrupted = dict(canary=dict(writes=2, flushes=1), writes=2, flushes=1)
            replies = [("private", completed), ("private", interrupted), ("-", completed),
                       ("private", interrupted), RuntimeError("private")]
            with patch.object(media, "boot", side_effect=replies), redirect_stdout(io.StringIO()):
                with self.assertRaisesRegex(RuntimeError, "private"):
                    media.exercise(args, root, bytearray(), [("a", "stop"), ("b", "stop")], dict(cases=[]))
            text = args.out.read_text()
            self.assertNotIn("private", text)
            result = json.loads(text)
            self.assertFalse(result["complete"])
            self.assertEqual([row["point"] for row in result["cases"]], ["a"])
            self.assertEqual(result["pending"], dict(point="b", fault="stop", mode="inspect",
                                                      interrupt=interrupted))
            with self.assertRaises(ValueError):
                check_canaries(result)


if __name__ == "__main__":
    unittest.main()
