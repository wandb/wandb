"""Generate the selector types with tools/generate-tool.py --generate."""

from collections.abc import Iterator

from google.protobuf.descriptor import Descriptor

from wandb.proto import wandb_system_metrics_pb2 as sm

# Run subscriptions never request host details from wandb-symon.
_HOST_DETAILS = {"host.cpu.cores", "host.load", "host.uptime_s"}


def _parents(keys: set[str]) -> set[str]:
    parents = set()
    for key in keys:
        while "." in key:
            key = key.rsplit(".", 1)[0]
            parents.add(key)
    return parents


def _measurements(
    message: Descriptor, prefix: str = ""
) -> Iterator[tuple[str, sm.MetricInfo]]:
    for field in message.fields:
        path = prefix + field.name
        if path in _HOST_DETAILS:
            continue
        options = field.GetOptions()
        if options.HasExtension(sm.metric):
            yield path, options.Extensions[sm.metric]
        elif field.message_type == sm.TpuRuntimeMetrics.Distribution.DESCRIPTOR:
            # Each kind names one metric, including all its percentiles.
            for kind in sm.TpuRuntimeMetrics.DistributionKind.DESCRIPTOR.values:
                options = kind.GetOptions()
                if options.HasExtension(sm.distribution):
                    yield path, options.Extensions[sm.distribution]
        elif field.message_type is not None:
            yield from _measurements(field.message_type, path + ".")


def catalog() -> dict[str, set[str]]:
    """Collect the paths and OpenTelemetry names available to a run."""
    paths: set[str] = set()
    names: set[str] = set()
    sample = sm.SystemMetricsSample.DESCRIPTOR
    assert sample is not None
    for path, info in _measurements(sample):
        paths.add(path)
        names.update(n.name for n in info.names)

    groups = _parents(paths)
    assert not (paths | groups) & names, "A metric name collides with a field path"
    return {
        "MetricPath": paths,
        "MetricName": names,
        "MetricGroup": groups,
        "MetricGlob": {"*"} | {p + ".*" for p in groups | _parents(names)},
    }


if __name__ == "__main__":
    import sys

    aliases = catalog()
    lines = ["", "from typing import Literal", ""]
    for alias, values in aliases.items():
        lines.append(f"{alias} = Literal[")
        lines.extend(f"    {value!r}," for value in sorted(values))
        lines.extend(["]", ""])
    lines.append(f"MetricSelector = Literal[{', '.join(aliases)}]")
    sys.stdout.write("\n".join(lines) + "\n")
