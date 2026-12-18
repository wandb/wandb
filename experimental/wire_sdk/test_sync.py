"""Exercise the synchronous facade only against a loopback backend."""

import unittest
from tempfile import TemporaryDirectory
from unittest.mock import patch

from . import sync as wandb
from .backend import Backend


class TestSync(unittest.TestCase):
    def setUp(self):
        directory = self.enterContext(TemporaryDirectory())
        self.enterContext(patch.dict("os.environ", WANDB_DIR=directory))
        self.server = self.enterContext(Backend())
        token = wandb._client.set(None)
        self.addCleanup(wandb._client.reset, token)
        self.assertTrue(wandb.login(key="a" * 40, host=self.server.url))

    def test_snapshot_order_and_drain(self):
        with wandb.init(project="test", id="sequence", batch_size=32) as run:
            self.assertEqual(run.entity, "test")
            data = {"nested": {"n": 0}}
            # Block the server until the caller has reused and mutated the payload.
            with self.server.freeze():
                for i in range(64):
                    data["nested"]["n"] = i
                    run.log(data)
            for i in range(64, 300):
                data["nested"]["n"] = i
                run.log(data)
            run.log({"tail": True}, commit=False)
            run.flush()
            rows = self.server.history(run.id)
            self.assertEqual(
                [r["nested"]["n"] for r in rows.values()], list(range(300))
            )
            self.assertEqual(run.step, 300)
            self.assertNotIn("tail", run.summary)
        self.assertTrue(self.server.history(run.id)[300]["tail"])
        self.assertTrue(run.journal_path.is_file())
        self.assertTrue(self.server.completed(run.id))
        run.finish()
        with self.assertRaises(RuntimeError):
            run.log({"late": 1})

    def test_committed_summary_and_custom_step(self):
        with wandb.init() as run:
            run.define_metric("loss", summary="min,mean", step_metric="epoch")
            run.log({"epoch": 7})
            run.log({"loss": 100}, commit=False)
            run.log({"loss": 4})
            run.log({"loss": 2})
        self.assertEqual(self.server.history(run.id)[2]["epoch"], 7)
        self.assertEqual(self.server.summary(run.id)["loss"], {"min": 2, "mean": 3})

    def test_save_and_finish_order(self):
        with wandb.init() as run:
            directory = run.journal_path.parent
            path = directory / "sample.txt"
            path.write_text("demo")
            self.assertEqual(run.save(path, base_path=directory), ["sample.txt"])
        streams = [
            body for path, body in self.server.requests if path.endswith("file_stream")
        ]
        self.assertEqual(streams[0]["uploaded"], ["sample.txt"])
        self.assertEqual(streams[1]["uploaded"], ["config.yaml", "wandb-summary.json"])
        self.assertTrue(streams[-1]["complete"])

    def test_metadata(self):
        with wandb.init(project="test", config={"width": 4}) as run:
            run.config.update({"width": 6}, allow_val_change=True)
            run.config["lr"] = 0.25
            run.summary.update({"best": 1})
            run.summary["final"] = 2
            run.name = "first"
            run.notes = "example"
            tags = ["demo"]
            run.tags = tags
            tags.append("late")
            run.mark_preempting()
            self.assertEqual(run.tags, ("demo",))
            self.assertEqual((run.name, run.notes), ("first", "example"))
            self.assertEqual(dict(run.config), {"width": 6, "lr": 0.25})
            self.assertEqual(run.summary["final"], 2)
        self.assertEqual(self.server.config(run.id), dict(run.config))
        self.assertEqual(self.server.summary(run.id)["best"], 1)
        self.assertTrue(self.server.was_ever_preempting(run.id))
        self.assertEqual(self.server.runs[run.id]["tags"], ["demo"])

    def test_independent_shared_writers(self):
        primary = wandb.Settings(mode="shared", x_label="main")
        worker = wandb.Settings(mode="shared", x_label="worker", x_primary=False)
        with wandb.init(id="same", settings=primary) as main:
            with wandb.init(id="same", settings=worker) as other:
                main.log({"rank": 0})
                other.log({"rank": 1})
                self.assertEqual(other.settings.x_label, "worker")
            self.assertFalse(self.server.completed("same"))
        self.assertEqual(len(self.server.writer_offsets("same")), 2)
        self.assertEqual(
            {v["rank"] for v in self.server.history("same").values()}, {0, 1}
        )
        self.assertTrue(self.server.completed("same"))

    def test_explicit_finish_flag_overrides_primary(self):
        settings = wandb.Settings(
            mode="shared", x_primary=True, x_update_finish_state=False
        )
        with wandb.init(settings=settings) as writer:
            writer.log({"loss": 1})
        self.assertFalse(self.server.completed(writer.id))

    def test_context_exception(self):
        with self.assertRaisesRegex(ValueError, "training failed"), wandb.init() as run:
            run.log({"tail": 3}, commit=False)
            raise ValueError("training failed")
        self.assertEqual(self.server.exit_code(run.id), 1)
        self.assertEqual(self.server.history(run.id)[0]["tail"], 3)

    def test_background_failure_stops_later_writes(self):
        run = wandb.init(batch_size=1)
        with patch.object(
            self.server, "_stream", side_effect=ValueError("failed")
        ) as send:
            run.log({"first": 1})
            run.log({"second": 2})
            with self.assertRaisesRegex(RuntimeError, "HTTP 400"):
                run.flush()
            with self.assertRaisesRegex(RuntimeError, "HTTP 400"):
                run.finish()
        send.assert_called_once()
        self.assertFalse(self.server.completed(run.id))
