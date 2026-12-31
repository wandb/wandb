"""Exercise standalone framing and read back logs with the native SDK reader."""

import json
import struct
import subprocess
import unittest
import zlib
from pathlib import Path
from tempfile import TemporaryDirectory

from .journal import Journal

CORE = Path(__file__).resolve().parents[2] / "wandb/bin/wandb-core"


def _read(path):
    records = subprocess.check_output(
        [
            str(CORE),
            "leet",
            "inspect",
            "--no-observability",
            "--json",
            "--run-file",
            str(path),
        ]
    )
    return [json.loads(line) for line in records.splitlines()]


class TestJournal(unittest.TestCase):
    def setUp(self):
        self.root = self.enterContext(TemporaryDirectory())

    def start(self, **options):
        log = Journal(self.root, entity="team", project="p", run_id="r", **options)
        self.addCleanup(log.close)
        return log

    def test_framing_and_distinct_segments(self):
        run = self.start()
        run.history({"_step": 0, "loss": 1})
        run.finish(0)
        run.close()
        self.assertNotEqual(run.path, self.start().path)
        with run.path.open("rb") as f:
            self.assertEqual(f.read(7), b":W&B\xe1\xbe\x00")
            for n in range(1, 5):
                crc, length, kind = struct.unpack("<IHB", f.read(7))
                self.assertEqual(kind, 1)
                data = f.read(length)
                self.assertEqual(zlib.crc32(b"\x01" + data), crc)
                self.assertEqual(data[:2], bytes([8, n]))  # Record.num
            self.assertFalse(f.read())

    @unittest.skipUnless(CORE.is_file(), "requires local wandb-core")
    def test_multiblock_and_metadata(self):
        run = self.start(resumed=True, config={"lr": 0.25}, tags=["one"])
        run.update(name="latest")
        run.config({"seed": 2})
        big = "λ" * 20000
        step = 2**53 + 1
        run.history({"_step": step, "value": big})
        run.summary({"best": 1})
        run.finish(-1)
        _, initial, changed, config, row, summary, end = _read(run.path)
        self.assertTrue(initial["run"]["resumed"])
        self.assertTrue(initial["run"]["resume"])
        self.assertEqual(initial["run"]["config"]["update"]["lr"], 0.25)
        self.assertEqual(changed["run"]["run_id"], "r")
        self.assertEqual(changed["run"]["tags"], ["one"])
        self.assertEqual(changed["run"]["display_name"], "latest")
        self.assertEqual(config["config"]["update"]["seed"], 2)
        self.assertEqual(row["history"]["step"]["num"], step)
        self.assertEqual(row["history"]["item"]["value"], big)
        self.assertEqual(summary["summary"]["update"]["best"], 1)
        self.assertEqual(end["exit"]["exit_code"], -1)

    @unittest.skipUnless(CORE.is_file(), "requires local wandb-core")
    def test_shared_worker_does_not_complete_run(self):
        run = self.start(shared=True, update_finish_state=False)
        run.history({"metric": 3})
        run.finish()
        _, start, row, end = _read(run.path)
        self.assertTrue(start["run"]["telemetry"]["feature"]["shared_mode"])
        self.assertNotIn("step", row["history"])
        self.assertNotIn("_step", row["history"]["item"])
        self.assertTrue(end["exit"]["not_complete"])
