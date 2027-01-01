"""The diagnostic must preserve block order and classify by entry time, not elapsed time."""

from itertools import permutations
from pathlib import Path
import runpy
import unittest

probe = runpy.run_path(str(Path(__file__).with_name("turns.py")))


class EventTurns(unittest.TestCase):
    def test_probe_path(self):
        # Go resolves an overlay relative to the checkout being built.
        # The previous checkout predates this probe.
        source = Path(__file__).resolve().with_name("turns.py")
        loaded = runpy.run_path(str(source.relative_to(Path.cwd(), walk_up=True)))
        self.assertTrue(loaded["PROBE"].is_absolute())
        self.assertTrue(loaded["PROBE"].is_file())

    def test_orders(self):
        runs = list(probe["order"]())
        self.assertEqual(len(runs), 64)
        arms = set(probe["ARMS"])
        for i in range(0, 64, 4):
            block = runs[i:i + 4]
            self.assertEqual(len({p for p, _ in block}), 1)
            self.assertEqual({a for _, a in block}, arms)
        for profile in ("sqlite-web", "postgres-web"):
            sequence = [a for p, a in runs if p == profile]
            self.assertEqual(len(sequence), 32)
            for i in (0, 16):
                group = sequence[i:i + 16]
                for column in range(4):
                    self.assertEqual(set(group[column::4]), arms)
                neighbors = [(arm, group[j + 1]) for j, arm in enumerate(group) if j % 4 != 3]
                self.assertCountEqual(neighbors, permutations(arms, 2))

    def setUp(self):
        self.result = dict(committed=2016, measured=[dict(elapsed_s=0.001, p99_ms=0.01) for _ in range(9)])
        self.spans = []
        for i in range(2016):
            start = 100 * i + 10
            # Every other event turn starts after entry but before this command ends.
            busy = i % 2 == 0
            self.spans.extend([[1, start, start + (50 if busy else 40)],
                               [2, start + (-5 if busy else 5), start + 60],
                               [3, start + 20, start + 30]])

    def measure(self):
        return probe["summarize"](self.result, self.spans)

    def test_interval_geometry(self):
        self.spans.reverse()  # the workers append in completion order
        report = self.measure()
        self.assertEqual(report["effects"], 2016)
        self.assertEqual(report["first_ns"], 20)
        self.assertEqual(report["batches"], [[1000000, 10000]] * 9)
        for busy, btime, itime, elapsed, overlap, delivered in report["positions"]:
            self.assertEqual((busy, btime, itime, delivered), (96, 50, 40, 192))
            self.assertEqual((elapsed, overlap), (19140, 96 * (65 + 55) - 5 - 20))

    def test_worker_edges_and_absent_states(self):
        # Include the start instant and exclude the end instant, even when
        # every entry in a batch sees the same worker state.
        for i in range(32, 224):
            self.spans[3 * i + 1][1] = self.spans[3 * i][1]
        for i in range(224, 448):
            self.spans[3 * (i - 1) + 1][2] = self.spans[3 * i][1]
            self.spans[3 * i + 1][1] = self.spans[3 * i][1] + 1
        first, second, _ = self.measure()["positions"]
        self.assertEqual(first[:3], [192, 45, None])
        self.assertEqual(second[:3], [0, None, 45])

    def test_invalid_evidence(self):
        for name, replacement in [
                ("extra value", [1, 10, 60, 7]),
                ("unknown span", [4, 10, 60]),
                ("boolean", [True, 10, 60]),
                ("inverted", [1, 70, 60]),
                ("serial overlap", [1, 10, 111]),
                ("delivery before first call", [1, 31, 60])]:
            with self.subTest(name=name), self.assertRaises(ValueError):
                self.spans[0] = replacement
                self.measure()
        self.spans[0] = [1, 10, 60]
        for name, replacement in [
                ("missing effect", [2, 30, 40]),
                ("outside worker", [3, 71, 72]),
                ("finish after turn", [3, 40, 75])]:
            with self.subTest(name=name), self.assertRaises(ValueError):
                self.spans[2] = replacement
                self.measure()

    def test_short_clock_or_call_crossing_batches(self):
        self.result["measured"][0]["elapsed_s"] = .000001
        with self.assertRaisesRegex(ValueError, "batch clock"):
            self.measure()
        self.result["measured"][0]["elapsed_s"] = .001
        self.spans[3 * (4 * 224 - 1)][2] += 500
        with self.assertRaisesRegex(ValueError, "crossed batch"):
            self.measure()


if __name__ == "__main__":
    unittest.main()
