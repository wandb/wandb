"""Collect call/HTTP pairs from selected real system-test functions on loopback."""

import contextlib
import inspect
import itertools
import json
import os
import re
import sys
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest.mock import patch

from .backend import Backend

MARK = "_origin_"
KEY = "a" * 40


def cases():
    from tests.system_tests.test_core import test_resume as r
    from tests.system_tests.test_core import test_wandb as w
    from tests.system_tests.test_core import test_wandb_init as i
    from tests.system_tests.test_core import test_wandb_integration as integ
    from tests.system_tests.test_core import test_wandb_login as login
    from tests.system_tests.test_core import test_wandb_run as run

    train = [
        (login.test_login_valid_key, {}),
        (login.test_login_invalid_key_no_verify, {}),
        (w.test_log_step, {}),
        (w.test_log_step_uncommitted, {}),
        (w.test_log_step_committed_same, {}),
        (w.test_log_empty_string, {}),
        (run.test_log__no_step_in_shared_mode, {}),
        (run.test_update_finish_state, {"update_finish_state": False}),
        (run.test_summary_update, {}),
        (w.test_run_configstatic, {}),
        (w.test_run_setname, {}),
        (w.test_run_settags, {}),
        (w.test_run_setnotes, {}),
        (r.test_resume__no_run__success, {"resume": "never"}),
        (r.test_resume__run_exists__success, {"resume": "must"}),
        (r.test_resume_run_with_notes, {}),
        (integ.test_mark_preempting, {}),
    ]
    held = [
        (w.test_log_multiple_cases_example, {}),
        (w.test_log_step_committed, {}),
        (w.test_log_step_committed_same_dropped, {}),
        (w.test_run_resumed, {}),
        (run.test_summary_from_history, {}),
        (run.test_update_finish_state, {"update_finish_state": True}),
        (r.test_resume__no_run__success, {"resume": "allow"}),
        (r.test_resume__run_exists__success, {"resume": "allow"}),
        (r.test_resume_overwrite_notes, {}),
        (r.test_resume_tags_preserve, {}),
        (r.test_resume_tags_overwrite, {}),
        (i.test_shared_mode_x_label, {}),
    ]
    for split, group in (("train", train), ("test", held)):
        for function, kwargs in group:
            yield split, function, kwargs
    for mode, update, tail in itertools.product(
        ("online", "shared"), (True, False), (True, False)
    ):
        yield "probe", sweep, dict(mode=mode, update=update, tail=tail)


def sweep(mode, update, tail):
    """Vary the inputs of the step tests to exercise missing combinations."""
    import wandb

    settings = wandb.Settings(x_update_finish_state=update)
    with wandb.init(
        mode=mode,
        project="probe",
        settings=settings,
        name="first",
        tags=["gpu"],
        notes="example",
        group="g",
        job_type="train",
        config={"size": 12},
    ) as run:
        if not update:
            if tail:
                run.log({"tail": 1}, commit=False)
            return
        run.log({"warmup": 0})
        for buffered, delta, commit in itertools.product(
            (False, True), (None, -1, 0, 7), (None, False, True)
        ):
            if buffered:
                run.log({"old": 2}, commit=False)
            step = (
                None if delta is None else (0 if mode == "shared" else run.step) + delta
            )
            run.log({"new": 3}, step=step, commit=commit)
            run.log({"drain": 1})
        if tail:
            run.log({"tail": 1}, commit=False)


class Snapshot:
    def __init__(self, server):
        self.server = server

    def freeze(self):
        return contextlib.nullcontext(self)

    def history(self, run_id):
        return {
            i: {k: v for k, v in row.items() if not k.startswith(MARK)}
            for i, row in self.server.history(run_id).items()
        }

    def __getattr__(self, name):
        return getattr(self.server, name)


class Recorder:
    """Instrument calls while letting the real SDK do all work, including IO."""

    def __init__(self, server, marked):
        import wandb

        self.server, self.marked = server, marked
        self.start, self.login = wandb.init, wandb.login
        self.calls = []
        self.ends = []
        self.counter = 0

    def sign_in(self, **kwargs):
        self.calls.append(dict(op="login", verify=kwargs.get("verify", True)))
        return self.login(**kwargs)

    def init(self, **kwargs):
        import wandb

        settings = kwargs.pop("settings", wandb.Settings())
        run = self.start(**kwargs, settings=settings)
        args = {
            **kwargs,
            "project": run.project,
            "id": run.id,
            "entity": run.entity,
            "mode": run.settings.mode,
            "update_finish_state": settings.x_update_finish_state,
        }
        self.calls.append(dict(op="init", args=args))
        self._observe_log(run, args["mode"] == "shared")
        finish = run._finish
        previous = {k: getattr(run, k) for k in ("name", "notes", "tags")}

        def record_finish(exit_code=None):
            changed = {
                k: getattr(run, k) for k, v in previous.items() if v != getattr(run, k)
            }
            if changed:
                self.calls.append(dict(op="update", data=changed))
            self.calls.append(dict(op="finish", code=exit_code or 0))
            finish(exit_code)
            self.ends.append(len(self.server.requests))

        def observe(obj, method, op):
            original = getattr(obj, method)

            def wrapper(*args, **kwargs):
                self.calls.append(dict(op=op, data=args[0] if args else {}))
                return original(*args, **kwargs)

            object.__setattr__(obj, method, wrapper)

        observe(run.config, "update", "config")
        observe(run.summary, "update", "summary")
        observe(run, "mark_preempting", "preempt")

        object.__setattr__(run, "_finish", record_finish)
        return run

    def _observe_log(self, run, shared):
        log = run.log
        seen = {k for k in run.summary if k.startswith(MARK)} if self.marked else set()

        def record_log(data, step=None, commit=None):
            self.counter += 1
            cursor = 0 if shared else run.step
            call = dict(op="log", data=data, step=step, commit=commit, cursor=cursor)
            if self.marked:
                call["marker"] = f"{MARK}{self.counter}"
                data = {**data, call["marker"]: 1}
            log(data, step=step, commit=commit)
            if self.marked:
                committed = {k for k in run.summary if k.startswith(MARK)}
                call["seen"] = sorted(committed - seen)
                seen.update(committed)
            self.calls.append(call)

        object.__setattr__(run, "log", record_log)


def clean(row):
    return {
        k: v for k, v in row.items() if k not in ("_runtime", "_timestamp", "_wandb")
    }


def _variables(body):
    fields = (
        "name",
        "entity",
        "project",
        "displayName",
        "groupName",
        "jobType",
        "config",
        "notes",
        "tags",
    )
    values = body.get("variables") or {}
    variables = {k: values[k] for k in fields if values.get(k) is not None}
    if "config" in variables:
        variables["config"] = clean(json.loads(variables["config"]))
    return variables


def _stream(body):
    stream = {
        k: v for k, v in body.items() if k in ("complete", "exitcode", "preempting")
    }
    for file, chunk in body.get("files", {}).items():
        if file in ("wandb-history.jsonl", "wandb-summary.json"):
            stream.setdefault("files", {})[file] = dict(
                offset=chunk["offset"],
                content=[clean(json.loads(v)) for v in chunk["content"]],
            )
    return stream


def normalize(requests, documents):
    """Keep HTTP operation names, user variables, offsets and payloads only."""
    result = []
    for path, body in requests:
        if path == "/graphql":
            op = re.search(r"\b(?:query|mutation)\s+(\w+)", body["query"])[1]
            if op not in {"Viewer", "RunResumeStatus", "UpsertBucket"}:
                continue
            documents[op] = body["query"]
            result.append(dict(op=op, variables=_variables(body)))
        elif path.endswith("/file_stream"):
            stream = _stream(body)
            if stream:
                result.append(dict(path=path, **stream))
    return result


def collect(server):
    import wandb

    docs, traces = {}, []
    for split, func, kwargs in cases():
        name = func.__name__ + str(tuple(kwargs.values()))
        recorder = Recorder(server, split != "test")
        start = len(server.requests)
        fixtures = dict(
            user=KEY, wandb_backend_spy=Snapshot(server), test_settings=wandb.Settings
        )
        params = {
            k: v for k, v in fixtures.items() if k in inspect.signature(func).parameters
        }
        sys.stderr.write(f"{split} {name}\n")
        with (
            patch.object(wandb, "init", recorder.init),
            patch.object(wandb, "login", recorder.sign_in),
        ):
            func(**params, **kwargs)
        requests = server.requests[start:]
        wire = normalize(requests, docs if split != "test" else {})
        ends = [len(normalize(server.requests[start:end], {})) for end in recorder.ends]
        traces.append(
            dict(
                case=name,
                split=split,
                calls=recorder.calls,
                wire=wire,
                ends=ends,
                requests=len(requests),
            )
        )
    return dict(docs=docs, traces=traces)


@contextlib.contextmanager
def local_sdk(server, **defaults):
    """Isolate the reference SDK's files, credentials and network destination."""
    with TemporaryDirectory() as tmp:
        env = dict(
            PATH=os.environ.get("PATH", os.defpath),
            HTTP_PROXY="http://127.0.0.1:1",
            HTTPS_PROXY="http://127.0.0.1:1",
            NO_PROXY="127.0.0.1",
            HOME=tmp,
            NETRC=tmp + "/netrc",
            WANDB_DIR=tmp,
            WANDB_API_KEY=KEY,
            WANDB_BASE_URL=server.url,
            WANDB_ERROR_REPORTING="false",
            WANDB_SILENT="true",
            WANDB_CONSOLE="off",
            WANDB_DISABLE_GIT="true",
            WANDB_DISABLE_CODE="true",
            WANDB_X_DISABLE_META="true",
            WANDB_X_DISABLE_STATS="true",
            WANDB_X_DISABLE_MACHINE_INFO="true",
            WANDB_X_SAVE_REQUIREMENTS="false",
            **defaults,
        )
        with patch.dict(os.environ, env, clear=True):
            import wandb

            try:
                yield wandb
            finally:
                wandb.teardown()


def main():
    with (
        Backend() as server,
        local_sdk(server, WANDB_PROJECT="trace", WANDB_ENTITY="test"),
    ):
        dataset = collect(server)
        text = json.dumps(dataset, separators=(",", ":"), sort_keys=True)
        if os.environ["WANDB_DIR"] in text or KEY in text or server.url in text:
            raise ValueError("Unexpected environment data in captured traces")
    Path(sys.argv[1]).write_text(text + "\n")


if __name__ == "__main__":
    main()
