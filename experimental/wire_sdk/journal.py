"""Write W&B v0 transaction logs using JSON-valued protobuf records."""

import json
import secrets
import struct
import time
import zlib
from pathlib import Path

from .transport import _client_id

# wandb/proto/wandb_internal.proto. This subset uses just two protobuf wire
# types: varints and length-delimited strings or embedded messages.
_HISTORY, _SUMMARY, _CONFIG, _RUN, _EXIT, _HEADER = 2, 3, 5, 17, 18, 21


def _varint(value):
    if not -(2**63) <= value < 2**63:
        raise ValueError("Value outside protobuf int64 range")
    value &= 2**64 - 1
    data = bytearray()
    while value > 127:
        data.append(128 | (value & 127))
        value >>= 7
    data.append(value)
    return bytes(data)


def _field(tag, value):
    if value is None:
        return b""
    if isinstance(value, int):
        return _varint(tag << 3) + _varint(value)
    if isinstance(value, str):
        value = value.encode()
    return _varint(tag << 3 | 2) + _varint(len(value)) + value


def _items(data):
    # Config, summary and history share the same key and value_json field IDs.
    return b"".join(
        _field(1, _field(1, key) + _field(16, json.dumps(value, allow_nan=False)))
        for key, value in data.items()
    )


def _metadata(name, notes, tags):
    return (
        _field(8, name)
        + _field(9, notes)
        + b"".join(_field(10, tag) for tag in tags or ())
    )


def _path(directory, run_id, offline):
    if not run_id or "/" in run_id or "\\" in run_id:
        raise ValueError("Invalid journal run ID")
    kind = "offline-run" if offline else "run"
    folder = (
        Path(directory) / "wandb" / f"{kind}-{time.strftime('%Y%m%d_%H%M%S')}-{run_id}"
    )
    try:
        folder.mkdir(parents=True)
    except FileExistsError:  # Resumed segments or shared writers in the same second.
        folder = folder.with_name(f"{folder.name}-{secrets.token_hex(4)}")
        folder.mkdir()
    (folder / "files").mkdir()
    return folder / f"run-{run_id}.wandb"


class Journal:
    """A single writer's run segment. The caller flushes pending rows on finish."""

    def __init__(
        self,
        directory,
        *,
        entity,
        project,
        run_id,
        name=None,
        config=None,
        resumed=False,
        shared=False,
        update_finish_state=True,
        group=None,
        job_type=None,
        notes=None,
        tags=None,
        segment_id=None,
        offline=False,
    ):
        self._shared = shared
        self._update_finish_state = update_finish_state
        self._num = 0
        self._start = time.monotonic()
        seconds, nanos = divmod(time.time_ns(), 10**9)
        self._meta = dict(name=name, notes=notes, tags=tags)
        self._identity = (
            _field(1, run_id)
            + _field(2, entity)
            + _field(3, project)
            + _field(6, group)
            + _field(7, job_type)
            + _field(17, _field(1, seconds) + _field(2, nanos))
            + _field(18, resumed)
            + _field(19, _field(3, _field(67, shared)))  # Telemetry.feature.shared_mode
            + _field(24, resumed)  # Request resume when replaying this segment.
            + _field(25, segment_id or _client_id())
        )
        run = self._identity + _metadata(**self._meta) + _field(4, _items(config or {}))
        self.path = _path(directory, run_id, offline)
        self._file = self.path.open("xb")
        try:
            self._file.write(struct.pack("<4sHB", b":W&B", 0xBEE1, 0))
            self._write(_HEADER, _field(1, _field(1, "0.0.0+wire-sdk")))
            self._write(_RUN, run)
        except BaseException:
            self.close()
            raise

    def update(self, *, name=None, notes=None, tags=None):
        # The local inspector treats the last RunRecord as a metadata snapshot.
        patch = dict(name=name, notes=notes, tags=tags)
        self._meta.update({k: v for k, v in patch.items() if v is not None})
        self._write(_RUN, self._identity + _metadata(**self._meta))

    def history(self, row):
        elapsed = time.monotonic() - self._start
        row = {"_timestamp": time.time(), "_runtime": elapsed, **row}
        step = b""
        if self._shared:
            row.pop("_step", None)
        elif "_step" in row:
            step = _field(2, _field(1, row["_step"]))
        self._write(_HISTORY, _items(row) + step + _field(3, int(elapsed * 1000)))

    def config(self, data):
        self._write(_CONFIG, _items(data))

    def summary(self, data):
        self._write(_SUMMARY, _items(data))

    def finish(self, exit_code=0):
        if not self._file.closed:
            with self._file:
                ms = int((time.monotonic() - self._start) * 1000)
                self._write(
                    _EXIT,
                    _field(1, exit_code)
                    + _field(3, not self._update_finish_state)
                    + _field(4, ms),
                )

    def close(self):
        self._file.close()

    def _write(self, tag, message):
        # core/pkg/leveldb/record.go: 32 KiB blocks, IEEE CRC over type + payload.
        self._num += 1
        remaining = memoryview(_field(1, self._num) + _field(tag, message))
        first = True
        while remaining:
            space = 32768 - self._file.tell() % 32768
            if space < 7:
                self._file.write(bytes(space))
                space = 32768
            chunk = remaining[: space - 7]
            remaining = remaining[len(chunk) :]
            if first:
                kind = 2 if remaining else 1  # first or full
            else:
                kind = 3 if remaining else 4  # middle or last
            crc = zlib.crc32(chunk, zlib.crc32(bytes([kind])))
            self._file.write(struct.pack("<IHB", crc, len(chunk), kind))
            self._file.write(chunk)
            first = False
        self._file.flush()
