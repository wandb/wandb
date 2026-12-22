"""Test export against HTTP-derived labels, including the runtime's indexing."""

import json
import unittest

from . import _log_plan, policy
from .network import predict
from .train import HERE, bindings, dataset, features, states


class TestExport(unittest.TestCase):
    def test_all_states(self):
        data = json.loads((HERE / "traces.json").read_text())
        # No held-out calls or responses may be required to recover the policy.
        for trace in data["traces"]:
            if trace["split"] == "test":
                trace.clear()
                trace["split"] = "test"
        model = json.loads((HERE / "model.json").read_text())
        plans, targets, _ = dataset(data)
        self.assertEqual(bindings(data), policy.FIELDS)
        for state, label, compiled in zip(
            states(), targets, policy.DECODED, strict=True
        ):
            self.assertEqual(predict(model["net"], features(state)), label)
            self.assertEqual(compiled, policy.Plan(**plans[label]))
            op, shared, pending, relation, commit, _ = state
            if op == "log":
                step = (None, 3, 4, 9)[relation]
                self.assertEqual(_log_plan(shared, pending, 4, step, commit), compiled)
