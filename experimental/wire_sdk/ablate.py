"""Measure generalization to unseen control states without using test traces."""

import json
import sys

from .network import fit, predict
from .train import HERE, dataset, examples, features, states


def _score(train, held, *, fixed_ids=False):
    """Fit once and count exact template matches on distinct unseen states."""
    # Keeping the full classifier's IDs leaves gaps for missing templates.
    # Renumbering by first occurrence builds a vocabulary from training alone.
    classes = list(dict.fromkeys(train.values()))
    targets = list(train.values())
    if not fixed_ids:
        targets = [classes.index(y) for y in targets]
    net = fit([features(s) for s in train], targets)
    correct = 0
    for state, expected in held.items():
        label = predict(net, features(state))
        correct += (label if fixed_ids else classes[label]) == expected
    return correct


def ablate():
    data = json.loads((HERE / "traces.json").read_text())
    traces = [t for t in data["traces"] if t["split"] in ("train", "probe")]
    cases = [t for t in traces if t["split"] == "train"]
    observed = {s for t in cases for s, _ in examples(t)}
    templates, targets, _ = dataset({"traces": traces})
    labels = dict(zip(states(), targets, strict=True))
    train = {s: y for s, y in labels.items() if s in observed}
    probes = {s: y for s, y in labels.items() if s not in observed}
    known = set(train.values())

    # Each fold excludes every occurrence of one log state, even across traces.
    logs = [s for s in labels if s[0] == "log"]
    correct = 0
    for state in logs:
        fold = labels.copy()
        expected = fold.pop(state)
        correct += _score(fold, {state: expected})

    return {
        "system_train": {
            "cases": len(cases),
            "states": len(train),
            "templates": len(known),
        },
        "with_probes": {"states": len(labels), "templates": len(templates)},
        "probe_only": {
            "states": len(probes),
            "states_with_known_template": sum(y in known for y in probes.values()),
            "correct_fixed_template_ids": _score(train, probes, fixed_ids=True),
            "correct_train_only_vocabulary": _score(train, probes),
        },
        "leave_one_log_state_out": {"states": len(logs), "correct": correct},
    }


if __name__ == "__main__":
    sys.stdout.write(json.dumps(ablate(), indent=2) + "\n")
