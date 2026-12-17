"""Fast standard-library tests. Run metrics.verify for actual SDK comparisons."""

import unittest

from . import Metrics
from .train import fit


class TestMetrics(unittest.TestCase):
    def test_induction_follows_observation(self):
        # An unfamiliar option, label and wire flag should still recover max.
        result = fit({"x": "peak"}, {"x": [55]}, {"x": {"highest": 13}})
        self.assertEqual(result["peak"][1:], ("highest", 3, 55))

    def test_running_summaries(self):
        m = Metrics()
        m.define_metric("loss", summary="min,max,first,mean,last")
        m.define_metric("quiet", summary="none,max")
        summary = {}
        for value in (2, -8, "missing", 12):
            summary = m.apply({"loss": value, "quiet": 1, "name": "copy"}, summary)
        self.assertEqual(
            summary["loss"], dict(first=2, last=12, min=-8, max=12, mean=2)
        )
        self.assertNotIn("quiet", summary)
        self.assertEqual(summary["name"], "copy")

    def test_glob_steps_and_explicit_override(self):
        m = Metrics()
        m.define_metric("train/*", summary="max", step_metric="epoch")
        m.define_metric("train/no", step_metric="epoch", step_sync=False)
        first = {"train/acc": 0.75}
        summary = m.apply(first, {})
        self.assertEqual(first["epoch"], 0)
        summary = m.apply({"epoch": 6}, summary)
        row = {"train/acc": 0.4}
        summary = m.apply(row, summary)
        self.assertEqual(row["epoch"], 6)
        self.assertEqual(summary["train/acc"], {"max": 0.75})
        row = {"train/no": 1}
        m.apply(row, summary)
        self.assertNotIn("epoch", row)
        for item in m.wire():
            if "5" in item:
                self.assertEqual(m.wire()[item["5"] - 1]["1"], "epoch")

    def test_nested_and_overwrite(self):
        m = Metrics()
        m.define_metric("valid.a", summary="min")
        m.define_metric("valid.a", summary="max")
        m.define_metric("score", summary="min")
        m.define_metric("score", summary="max", overwrite=True)
        result = m.apply({"valid": {"a": 2}, "score": 3}, {})
        self.assertEqual(result["valid"]["a"], {"min": 2, "max": 2})
        self.assertEqual(result["score"], {"max": 3})
        with self.assertRaises(ValueError):
            m.define_metric("loss", summary="median")
