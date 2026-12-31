from __future__ import annotations

import gzip
import json

from starlette.datastructures import Headers

from tests.fixtures.wandb_backend_spy.spy import (
    _FILESTREAM_PROTO_CONTENT_TYPE,
    WandbBackendSpy,
)
from tests.system_tests.proto import wandb_filestream_v1_pb2


def test_post_file_stream_json_and_proto_fill_same_stores():
    json_spy = WandbBackendSpy()
    json_payload = {
        "files": {
            "output.log": {"offset": 0, "content": ["hello", "world"]},
            "wandb-summary.json": {"offset": 0, "content": [json.dumps({"loss": 0.5})]},
        },
        "uploaded": ["a.txt", "b.txt"],
        "preempting": True,
        "complete": True,
        "exitcode": 0,
    }
    json_spy.post_file_stream(
        json.dumps(json_payload).encode(),
        Headers({"content-type": "application/json"}),
        b"{}",
        entity="ent",
        project="proj",
        run_id="run1",
    )

    upload = wandb_filestream_v1_pb2.FileStreamUpload()
    out_chunk = upload.files.add()
    out_chunk.name = "output.log"
    out_chunk.offset = 0
    out_chunk.content.extend(["hello", "world"])
    summary_chunk = upload.files.add()
    summary_chunk.name = "wandb-summary.json"
    summary_chunk.offset = 0
    summary_chunk.content.append(json.dumps({"loss": 0.5}))
    upload.uploaded.extend(["a.txt", "b.txt"])
    upload.preempting = True
    upload.complete = True
    upload.exit_code = 0

    proto_spy = WandbBackendSpy()
    proto_spy.post_file_stream(
        upload.SerializeToString(),
        Headers({"content-type": _FILESTREAM_PROTO_CONTENT_TYPE}),
        b"{}",
        entity="ent",
        project="proj",
        run_id="run1",
    )

    with json_spy.freeze() as js, proto_spy.freeze() as ps:
        assert ps.output(run_id="run1") == js.output(run_id="run1")
        assert ps.summary(run_id="run1") == js.summary(run_id="run1")
        assert ps.uploaded_files(run_id="run1") == js.uploaded_files(run_id="run1")
        assert ps.was_ever_preempting(run_id="run1") is True
        assert ps.completed(run_id="run1") is True
        assert ps.exit_code(run_id="run1") == 0
        assert ps.typed_history_chunks(run_id="run1") == []
        assert ps.file_stream_content_types(run_id="run1") == [
            _FILESTREAM_PROTO_CONTENT_TYPE
        ]
        assert js.file_stream_content_types(run_id="run1") == ["application/json"]


def test_post_file_stream_proto_gzip_and_history_chunk():
    spy = WandbBackendSpy()
    upload = wandb_filestream_v1_pb2.FileStreamUpload()
    upload.history.offset = 5
    upload.history.row_count = 3

    spy.post_file_stream(
        gzip.compress(upload.SerializeToString()),
        Headers(
            {
                "content-type": f"{_FILESTREAM_PROTO_CONTENT_TYPE}; charset=binary",
                "content-encoding": "gzip",
            }
        ),
        b"{}",
        entity="ent",
        project="proj",
        run_id="run2",
    )

    with spy.freeze() as snapshot:
        assert snapshot.typed_history_chunks(run_id="run2") == [(5, 3)]
        assert snapshot.history(run_id="run2") == {}
        assert snapshot.exit_code(run_id="run2") is None
        assert snapshot.completed(run_id="run2") is False
        assert snapshot.file_stream_content_encodings(run_id="run2") == ["gzip"]
