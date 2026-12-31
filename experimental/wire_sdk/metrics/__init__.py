"""Apply short learned reduction programs to committed W&B history rows."""

from dataclasses import dataclass
from functools import cached_property

from .policy import INITIAL, RULES, SYNC


@dataclass(frozen=True)
class _Definition:
    terms: tuple = ()
    axis: str | None = None
    sync: bool = False
    hidden: bool = False

    def combine(self, terms):
        if not terms:
            return self.terms
        # Suppression lasts only until the next explicit summary definition.
        kept = tuple(t for t in self.terms if RULES[t][1] is not None)
        return tuple(dict.fromkeys(kept + terms))

    @cached_property
    def program(self):
        rules = [RULES[t] for t in self.terms or ("",)]
        priority = max(rule[0] for rule in rules)
        return {key: slot for rank, key, slot, *_ in rules if rank == priority}


class Metrics:
    """One set of declarations, step values and running accumulators per run."""

    def __init__(self):
        self._definitions = {}
        self._axes = {}
        self._stats = {}

    def define_metric(
        self,
        name,
        step_metric=None,
        step_sync=None,
        hidden=None,
        summary=None,
        overwrite=None,
    ):
        if not name or "*" in name[:-1]:
            raise ValueError("Expected a metric name or a trailing wildcard")
        if step_metric is not None and (
            not step_metric or "." in step_metric or "*" in step_metric
        ):
            raise ValueError("Expected a top-level step metric")
        terms = tuple(summary.lower().split(",")) if summary else ()
        if any(not t or t not in RULES for t in terms):
            raise ValueError("Unknown summary operation")
        previous = (
            _Definition() if overwrite else self._definitions.get(name, _Definition())
        )
        if step_metric:
            self._axes.setdefault(step_metric, INITIAL)
        sync = step_metric is not None and SYNC[(None, False, True).index(step_sync)]
        self._definitions[name] = _Definition(
            previous.combine(terms),
            step_metric or previous.axis,
            previous.sync or sync,
            previous.hidden or bool(hidden),
        )

    def _lookup(self, name):
        if name in self._definitions:
            return self._definitions[name]
        if not name.startswith("_"):
            for pattern, rule in self._definitions.items():
                if pattern.endswith("*") and name.startswith(pattern[:-1]):
                    return rule
        return None

    def apply(self, row, summary):
        """Insert synchronized axes in the committed row and return the next summary."""
        for axis in self._axes:
            if type(row.get(axis)) in (int, float):
                self._axes[axis] = row[axis]
        for key in tuple(row):
            rule = self._lookup(key)
            if rule and rule.sync:
                row.setdefault(rule.axis, self._axes[rule.axis])
        return self._summarize(row, summary, "")

    def _summarize(self, row, summary, prefix):
        result = summary.copy() if isinstance(summary, dict) else {}
        for key, value in row.items():
            name = prefix + key.replace(".", r"\.")
            if isinstance(value, dict):
                result[key] = self._summarize(value, result.get(key), name + ".")
                continue
            rule = self._lookup(name)
            if not rule or rule.program.get("") == 1:
                result[key] = value
            elif None not in rule.program:
                result[key] = self._reduce(name, value, rule.program)
        return result

    def _reduce(self, name, value, program):
        first, low, high, total, count = self._stats.get(name, (value, 0, 0, 0.0, 0))
        if type(value) in (int, float):
            low = min(low, value) if count else value
            high = max(high, value) if count else value
            total += value
            count += 1
        if not count and 4 in program.values():
            raise ValueError("A mean requires numeric observations")
        self._stats[name] = first, low, high, total, count
        registers = (first, value, low, high, total / count if count else None)
        if "" in program:
            return registers[program[""]]
        return {key: registers[slot] for key, slot in program.items()}

    def wire(self):
        """Encode the run config's metric list, with one-based step references."""
        axes = (d.axis for d in self._definitions.values() if d.axis)
        names = list(dict.fromkeys((*self._definitions, *axes)))
        indices = {name: i for i, name in enumerate(names, 1)}
        entries = []
        for name in names:
            d = self._definitions.get(name, _Definition())
            glob = name.endswith("*")
            options = (d.sync, d.hidden, not glob and name in self._definitions)
            entry = {
                "2" if glob else "1": name,
                "6": [i for i, active in enumerate(options, 1) if active],
                "7": sorted(flag for term in d.terms for flag in RULES[term][3:]),
            }
            if d.axis:
                entry["5"] = indices[d.axis]
            entries.append(entry)
        return entries
