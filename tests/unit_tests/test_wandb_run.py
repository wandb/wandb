import copy
import platform
import time
from datetime import datetime, timezone
from decimal import Decimal
from fractions import Fraction
from types import MappingProxyType
from uuid import UUID

import numpy as np
import pytest
import wandb
from wandb.apis import public
from wandb.proto import wandb_internal_pb2 as pb
from wandb.sdk import wandb_login, wandb_run

REFERENCE_ATTRIBUTES = set(
    [
        "alert",
        "config",
        "config_static",
        "define_metric",
        "dir",
        "disabled",
        "display",
        "entity",
        "finish",
        "finish_artifact",
        "group",
        "id",
        "job_type",
        "link_artifact",
        "link_model",
        "log",
        "log_artifact",
        "log_code",
        "log_event",
        "log_model",
        "mark_preempting",
        "name",
        "notes",
        "offline",
        "path",
        "pin_config_keys",
        "project",
        "project_url",
        "restore",
        "resumed",
        "save",
        "settings",
        "start_time",
        "status",
        "step",
        "summary",
        "sweep_id",
        "sweep_url",
        "sync_dir",
        "tags",
        "to_html",
        "unwatch",
        "upsert_artifact",
        "url",
        "use_artifact",
        "use_model",
        "watch",
        "write_logs",
    ]
)


def test_run_step_property():
    with wandb.init(mode="offline") as run:
        run.log(dict(this=1))
        run.log(dict(this=2))
        assert run.step == 2


def test_log_avoids_mutation():
    with wandb.init(mode="offline") as run:
        image = wandb.Image(np.zeros((2, 2, 3), dtype=np.uint8))
        chart = wandb.plot.line(wandb.Table(["x", "y"], [[1, 2]]), "x", "y")
        d = dict(this=1, nested=dict(image=image, chart=chart))
        run.log(d)
        assert d == dict(this=1, nested=dict(image=image, chart=chart))


def test_display():
    with wandb.init(mode="offline") as run:
        assert run.display() is False


@pytest.mark.parametrize(
    "config, sweep_config, expected_config",
    [
        (
            dict(param1=2, param2=4),
            dict(),
            dict(param1=2, param2=4),
        ),
        (
            dict(param1=2, param2=4),
            dict(param3=9),
            dict(param1=2, param2=4, param3=9),
        ),
        (
            dict(param1=2, param2=4),
            dict(param2=8, param3=9),
            dict(param1=2, param2=8, param3=9),
        ),
    ],
)
def test_run_config(mock_run, config, sweep_config, expected_config):
    run = mock_run(config=config, sweep_config=sweep_config)
    assert dict(run.config) == expected_config


def test_run_urls(mock_run):
    base_url = "https://my.cool.site.com"
    entity = "me"
    project = "lol"
    run_id = "my-run"
    run = mock_run(
        settings=wandb.Settings(
            base_url=base_url,
            entity=entity,
            project=project,
            run_id=run_id,
        )
    )
    assert run.project_url == f"{base_url}/{entity}/{project}"
    assert run.url == f"{base_url}/{entity}/{project}/runs/{run.id}"


def test_run_publish_config(mock_run, parse_records, record_q):
    run = mock_run()
    run.config.t = 1
    run.config.t2 = 2

    parsed = parse_records(record_q)

    assert len(parsed.records) == 2
    assert len(parsed.summary) == 0

    config = parsed.config
    assert len(config) == 2
    assert config[0]["t"] == "1"
    assert config[1]["t2"] == "2"


def test_run_publish_history(mock_run, parse_records, record_q):
    run = mock_run()
    run.log(dict(this=1))
    run.log(dict(that=2))

    parsed = parse_records(record_q)

    assert len(parsed.records) == 2
    assert len(parsed.summary) == 0

    history = parsed.history or parsed.partial_history
    assert len(history) == 2
    assert history[0]["this"] == "1"
    assert history[1]["that"] == "2"


@pytest.mark.parametrize(
    "kwargs, reason",
    [
        ({"name": ""}, "name"),
        ({"name": 1}, "name"),
        ({"message": 1}, "message"),
        ({"level": "critical"}, "level"),
        ({"level": None}, "level"),
        ({"attributes": []}, "attributes"),
        ({"attributes": {"a": Decimal("1.5")}}, "attributes"),
        ({"attributes": {"a": np.bool_(True)}}, "attributes"),
        ({"attributes": {1: "value"}}, "attributes"),
        ({"attributes": {"a": []}}, "attributes"),
        ({"at": "now"}, "at"),
        ({"at": {"a": Decimal("1.5")}}, "at"),
        ({"at": {"a": np.bool_(True)}}, "at"),
        ({"at": {}}, "at"),
        ({"at": {"a": 1, "b": 2}}, "at"),
        ({"at": {"": 1}}, "at"),
        ({"at": {1: 1}}, "at"),
        ({"at": {"a": True}}, "at"),
        ({"at": {"a": "1"}}, "at"),
        ({"at": {"a": np.str_("1")}}, "at"),
        ({"at": {"a": float("inf")}}, "at"),
        ({"at": {"a": float("-inf")}}, "at"),
        ({"at": {"a": float("nan")}}, "at"),
        ({"at": {"a": np.float32("nan")}}, "at"),
        ({"at": {"a": np.float64("inf")}}, "at"),
        ({"at": {"a": 10**400}}, "represent"),
        ({"at": {"_step": -1}}, "_step"),
        ({"at": {"_step": np.int64(-1)}}, "_step"),
        ({"at": {"_step": 1.0}}, "_step"),
        ({"at": {"_step": np.float32(3)}}, "_step"),
        ({"at": {"_step": True}}, "at"),
        ({"at": {"_step": np.bool_(True)}}, "at"),
        ({"at": {"_step": 2**63}}, "represent"),
        ({"attributes": {"a": 2**63}}, "represent"),
        ({"attributes": {"a": np.uint64(2**63)}}, "represent"),
        ({"name": "\ud800"}, "name"),
    ],
)
def test_log_event_warns_and_drops_invalid_input(
    mock_run, record_q, monkeypatch, capsys, kwargs, reason
):
    run = mock_run()
    monkeypatch.setattr("wandb.errors.term._printed_messages", set())
    for _ in range(2):
        assert run.log_event(**({"name": "checkpoint"} | kwargs)) is None
    assert record_q.empty()
    warnings = capsys.readouterr().err
    assert warnings.count("run.log_event() dropped an event") == 1
    assert reason in warnings


def test_log_event_warning_reasons_are_deduplicated(mock_run, monkeypatch, capsys):
    monkeypatch.setattr("wandb.errors.term._printed_messages", set())
    for _ in range(2):
        run = mock_run()
        for _ in range(2):
            run.log_event("")
            run.log_event("checkpoint", level="bad")
    warnings = capsys.readouterr().err
    assert warnings.count("run.log_event() dropped an event") == 2
    assert "invalid name" in warnings
    assert "invalid level" in warnings


@pytest.mark.parametrize("level", ["debug", "iNfO", "WARN", "error", "FaTaL"])
def test_log_event_level(mock_run, record_q, level):
    mock_run().log_event("checkpoint", level=level)
    assert record_q.get_nowait().event.level == pb.EventLevel.Value(
        "EVENT_LEVEL_" + level.upper()
    )


@pytest.mark.parametrize(
    "at, anchor, value",
    [
        (None, None, None),
        ({"_step": 0}, "step", 0),
        ({"_step": 12000}, "step", 12000),
        ({"_step": np.int64(3)}, "step", 3),
        ({"_step": np.uint64(2**63 - 1)}, "step", 2**63 - 1),
        ({"global_step": np.int64(5)}, "metric", ("global_step", 5.0)),
        ({"tokens_seen": np.float32(0.5)}, "metric", ("tokens_seen", 0.5)),
        ({"tokens_seen": Fraction(3, 2)}, "metric", ("tokens_seen", 1.5)),
        ({"tokens_seen": 4.2e9}, "metric", ("tokens_seen", 4.2e9)),
        (MappingProxyType({"tokens_seen": 0}), "metric", ("tokens_seen", 0)),
        (datetime(2020, 1, 1, tzinfo=timezone.utc), "time", 1577836800),
        (datetime(2020, 1, 1), "time", datetime(2020, 1, 1).timestamp()),
    ],
)
def test_log_event_anchor(mock_run, record_q, at, anchor, value):
    mock_run().log_event("checkpoint", at=at)
    event = record_q.get_nowait().event
    assert event.WhichOneof("anchor") == anchor
    if anchor == "step":
        assert event.step == value
    elif anchor == "metric":
        assert (event.metric.name, event.metric.value) == value
    elif anchor == "time":
        assert event.time.seconds + event.time.nanos / 1e9 == value


@pytest.mark.parametrize(
    "value, field, expected",
    [
        (np.int64(5), "integer", 5),
        (np.int64(-(2**63)), "integer", -(2**63)),
        (np.uint64(2**63 - 1), "integer", 2**63 - 1),
        (np.float32(0.5), "number", 0.5),
        (np.float64(1.5), "number", 1.5),
        (Fraction(3, 2), "number", 1.5),
        (True, "boolean", True),
        ("1", "text", "1"),
    ],
)
def test_log_event_numeric_attributes(mock_run, record_q, value, field, expected):
    mock_run().log_event("checkpoint", attributes={"value": value})
    attribute = record_q.get_nowait().event.attributes["value"]
    assert attribute.WhichOneof("value") == field
    assert getattr(attribute, field) == expected


@pytest.mark.parametrize(
    "value",
    [float("inf"), float("-inf"), float("nan"), np.float32("nan"), np.float64("inf")],
)
def test_log_event_publishes_nonfinite_attributes(mock_run, record_q, value):
    mock_run().log_event(
        "optimizer_step_skipped", attributes={"grad_norm": value, "batch_id": 42}
    )
    record = pb.Record.FromString(record_q.get_nowait().SerializeToString())
    attributes = record.event.attributes
    assert attributes["grad_norm"].WhichOneof("value") == "number"
    assert attributes["grad_norm"].number == pytest.approx(value, nan_ok=True)
    assert attributes["batch_id"].integer == 42


@pytest.mark.skipif(not hasattr(time, "tzset"), reason="requires time.tzset")
def test_log_event_preserves_datetime_precision(mock_run, record_q, monkeypatch):
    occurred = datetime(9999, 12, 31, 23, 59, 59, 999999, tzinfo=timezone.utc)
    try:
        with monkeypatch.context() as context:
            context.setenv("TZ", "Etc/GMT-1")
            time.tzset()
            mock_run().log_event("checkpoint", at=occurred)
            event = record_q.get_nowait().event
            assert event.time.ToDatetime(tzinfo=timezone.utc) == occurred
    finally:
        time.tzset()


def test_log_event_deduplicates_encoding_warning(
    mock_run, record_q, monkeypatch, capsys
):
    monkeypatch.setattr("wandb.errors.term._printed_messages", set())
    run = mock_run()
    for value in [2**63, 2**64]:
        run.log_event("checkpoint", attributes={"count": value})
    assert record_q.empty()
    assert capsys.readouterr().err.count("run.log_event() dropped an event") == 1


def test_log_event_publishes_typed_record(mock_run, record_q, monkeypatch):
    run = mock_run()
    monkeypatch.setattr(time, "time_ns", lambda: 1_700_000_000_123_456_789)
    run.log_event(
        "checkpoint",
        "Saved",
        level="wArN",
        at={"tokens_seen": 0.0},
        attributes=MappingProxyType(
            {"text": "é" * 4097, "count": 0, "rate": 0.5, "ok": False}
        ),
    )
    record = record_q.get_nowait()
    record = type(record).FromString(record.SerializeToString())
    assert record.WhichOneof("record_type") == "event"
    assert not record.control.local
    event = record.event
    assert UUID(event.event_id).version == 4
    assert event.name == "checkpoint"
    assert event.message == "Saved" and event.HasField("message")
    assert event.level == pb.EVENT_LEVEL_WARN
    assert event.WhichOneof("anchor") == "metric"
    assert event.metric.name == "tokens_seen" and event.metric.value == 0.0
    assert event.logged_at.seconds == 1_700_000_000
    assert event.logged_at.nanos == 123_456_789
    assert set(event.attributes) == {"text", "count", "rate", "ok"}
    assert event.attributes["text"].text == "é" * 4097
    assert event.attributes["count"].WhichOneof("value") == "integer"
    assert event.attributes["count"].integer == 0
    assert event.attributes["rate"].number == 0.5
    assert event.attributes["ok"].WhichOneof("value") == "boolean"
    assert not event.attributes["ok"].boolean


def test_log_event_leaves_server_policy_to_server(mock_run, record_q):
    attributes = {
        key: True
        for key in ["", "_step", "logged_at_ms", "step", "severity", "has-dash", "é"]
    }
    attributes.update({str(i): i for i in range(40)})
    mock_run().log_event("é" * 4097, "", attributes=attributes)
    event = record_q.get_nowait().event
    assert event.name == "é" * 4097
    assert event.HasField("message") and event.message == ""
    assert set(event.attributes) == set(attributes)


def test_log_event_distinct_ids_and_default_anchor(mock_run, record_q):
    run = mock_run()
    for _ in range(2):
        run.log_event("checkpoint")
    first = record_q.get_nowait().event
    second = record_q.get_nowait().event
    assert first.event_id != second.event_id
    assert first.level == pb.EVENT_LEVEL_INFO
    assert not first.HasField("message")
    assert first.WhichOneof("anchor") is None


@pytest.mark.parametrize("at", [None, {"tokens_seen": 42}, datetime.now(timezone.utc)])
def test_log_event_shared_mode_accepts_nonstep_anchors(mock_run, record_q, at):
    mock_run(settings={"mode": "shared"}).log_event("checkpoint", at=at)
    assert record_q.get_nowait().event.WhichOneof("anchor") != "step"


def test_log_event_rejects_step_in_shared_mode(mock_run, record_q, monkeypatch, capsys):
    monkeypatch.setattr("wandb.errors.term._printed_messages", set())
    run = mock_run(settings={"mode": "shared"})
    for step in [0, 12000]:
        run.log_event("checkpoint", at={"_step": step})
    assert record_q.empty()
    warnings = capsys.readouterr().err
    assert warnings.count("run.log_event() dropped an event") == 1
    assert "shared" in warnings


def test_log_event_rejects_finished_run(mock_run):
    run = mock_run()
    run._is_finished = True
    with pytest.raises(wandb.errors.UsageError, match="log_event"):
        run.log_event("checkpoint")


def test_log_event_is_noop_on_disabled_run():
    with wandb.init(mode="disabled") as run:
        assert run.log_event("") is None


@pytest.mark.skipif(
    platform.system() == "Windows",
    reason="numpy.float128 does not exist on windows",
)
@pytest.mark.skipif(
    platform.system() == "Darwin" and platform.machine() == "arm64",
    reason="numpy.float128 does not exist on Macs with the Apple M1 chip",
)
# @pytest.mark.GH2255 #TODO think of a marker format for tests that fix reported issues
def test_numpy_high_precision_float_downcasting(mock_run, parse_records, record_q):
    run = mock_run()
    run.log(dict(this=np.float128(0.0)))

    parsed = parse_records(record_q)

    assert len(parsed.records) == 1
    assert len(parsed.summary) == 0

    history = parsed.history or parsed.partial_history
    assert len(history) == 1
    assert history[0]["this"] == "0.0"


def test_mark_preempting(mock_run, parse_records, record_q):
    run = mock_run()
    run.log(dict(this=1))
    run.log(dict(that=2))
    run.mark_preempting()

    parsed = parse_records(record_q)

    assert len(parsed.records) == 3

    assert len(parsed.preempting) == 1
    assert parsed.records[-1].HasField("preempting")


def test_run_pub_config(mock_run, record_q, parse_records):
    run = mock_run()
    run.config.t = 1
    run.config.t2 = 2

    parsed = parse_records(record_q)
    assert len(parsed.records) == 2
    assert len(parsed.summary) == 0
    assert len(parsed.config) == 2
    assert parsed.config[0]["t"] == "1"
    assert parsed.config[1]["t2"] == "2"


def test_run_pub_history(mock_run, record_q, parse_records):
    run = mock_run()
    run.log(dict(this=1))
    run.log(dict(that=2))

    parsed = parse_records(record_q)
    assert len(parsed.records) == 2
    assert len(parsed.summary) == 0
    history = parsed.history or parsed.partial_history
    assert len(history) == 2
    assert history[0]["this"] == "1"
    assert history[1]["that"] == "2"


def test_use_artifact_offline(mock_run):
    run = mock_run(settings=wandb.Settings(mode="offline"))
    with pytest.raises(Exception) as e_info:
        run.use_artifact("boom-data")
        assert str(e_info.value) == "Cannot use artifact when in offline mode."


def test_run_basic():
    s = wandb.Settings()
    c = dict(
        param1=2,
        param2=4,
        param3=set(range(10)),
        param4=list(range(10, 20)),
        param5=tuple(range(20, 30)),
        dict_param=dict(
            a=list(range(10)), b=tuple(range(10, 20)), c=set(range(20, 30))
        ),
    )
    run = wandb_run.Run(settings=s, config=c)
    assert dict(run.config) == dict(
        param1=2,
        param2=4,
        param3=list(range(10)),
        param4=list(range(10, 20)),
        param5=list(range(20, 30)),
        dict_param=dict(
            a=list(range(10)), b=list(range(10, 20)), c=list(range(20, 30))
        ),
    )


def test_run_sweep():
    s = wandb.Settings()
    c = dict(param1=2, param2=4)
    sw = dict(param3=9)
    run = wandb_run.Run(settings=s, config=c, sweep_config=sw)
    assert dict(run.config) == dict(param1=2, param2=4, param3=9)


def test_run_sweep_overlap():
    s = wandb.Settings()
    c = dict(param1=2, param2=4)
    sw = dict(param2=8, param3=9)
    run = wandb_run.Run(settings=s, config=c, sweep_config=sw)
    assert dict(run.config) == dict(param1=2, param2=8, param3=9)


def test_run_deepcopy():
    s = wandb.Settings()
    c = dict(param1=2, param2=4)
    run = wandb_run.Run(settings=s, config=c)
    run2 = copy.deepcopy(run)
    assert id(run) == id(run2)


@pytest.mark.parametrize(
    "settings, expected",
    [
        ({}, False),
        ({"resume": False}, False),
        ({"resume": True}, True),
        ({"resume": "auto"}, True),
        ({"resume": "allow"}, True),
        ({"resume": "never"}, True),
        ({"resume": "must"}, True),
    ],
)
def test_resumed_run_resume_file_state(mocker, mock_run, tmp_path, settings, expected):
    tmp_file = tmp_path / "test_resume.json"
    tmp_file.write_text("{'run_id': 'test'}")

    mocker.patch("wandb.sdk.wandb_settings.Settings.resume_fname", tmp_file)

    run = mock_run(use_magic_mock=True, settings=settings)
    run._on_ready()

    assert tmp_file.exists() == expected


def test_new_attributes(mock_run):
    run = mock_run()
    current_attributes = set([attr for attr in dir(run) if not attr.startswith("_")])
    added_attributes = current_attributes - REFERENCE_ATTRIBUTES
    removed_attributes = REFERENCE_ATTRIBUTES - current_attributes
    assert not added_attributes, f"New attributes: {added_attributes}"
    assert not removed_attributes, f"Removed attributes: {removed_attributes}"


def test_public_api_uses_api_key(mock_run, mocker):
    api_key = "anything"

    mock_api_class = mocker.patch.object(public, "Api")
    mock_api_instance = mocker.MagicMock()
    mock_api_class.return_value = mock_api_instance
    run = mock_run(settings=wandb.Settings(api_key=api_key))

    api = run._public_api()

    mock_api_class.assert_called_once_with(
        # overrides from mock_run
        {
            "base_url": "https://api.forge.coreweave.com",
            "run": None,
            "entity": "",
            "project": "",
        },
        api_key=api_key,
        _verify_credentials=False,
    )
    assert api is mock_api_instance


def test_public_api_skips_credential_check(mock_run, mocker):
    mock_verify_login = mocker.patch.object(wandb_login, "_verify_login")
    run = mock_run(settings=wandb.Settings(api_key="1234" * 10))

    api = run._public_api()

    assert isinstance(api, public.Api)
    mock_verify_login.assert_not_called()


def test_public_api_is_cached(mock_run, mocker):
    mock_api_class = mocker.patch.object(public, "Api")
    mock_api_instance = mocker.MagicMock()
    mock_api_class.return_value = mock_api_instance
    run = mock_run()

    api1 = run._public_api()
    api2 = run._public_api()

    assert api1 is api2
    assert api1 is run._cached_public_api
    mock_api_class.assert_called_once()
