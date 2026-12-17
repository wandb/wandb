"""Run one segment of the same synthetic training job with either W&B or ROFL."""

import argparse
import json
import os
import sys
import time
from pathlib import Path

EPOCHS = 24
LR = 0.125


def train(run, *, rank, start, stop, weights):
    """Fit y = 3x - 1 using full-batch gradient descent on two synthetic shards."""
    scale = 0.8 if rank else 1.0
    xs = [scale * i / 16 for i in range(-32, 33)]
    w, b = weights
    for epoch in range(start, stop):
        error = [w * x + b - (3 * x - 1) for x in xs]
        loss = sum(e**2 for e in error) / len(xs)
        grad = sum(e * x for e, x in zip(error, xs, strict=True))
        w -= LR * 2 * grad / len(xs)
        b -= LR * 2 * sum(error) / len(xs)
        run.log({"epoch": epoch, "rank": rank, "loss": loss}, commit=False)
        run.log({"weight": w, "bias": b}, commit=True)
    return w, b


def wait_for(path):
    deadline = time.monotonic() + 90
    while not path.exists():
        if time.monotonic() > deadline:
            raise TimeoutError(f"Missing peer signal {path.name}")
        time.sleep(0.05)


def segment(wandb, args):
    root = args.output.resolve() / args.client / args.id
    directory = root / args.phase
    directory.mkdir(parents=True, exist_ok=False)
    worker = args.phase == "worker"
    shared = worker or args.phase == "primary"
    resume = args.phase == "resume"
    scenario = (
        "shared" if shared else "continuous" if args.phase == "continuous" else "resume"
    )
    checkpoint = root / "checkpoint.json"
    weights = json.loads(checkpoint.read_text()) if resume else [0.0, 0.0]
    settings = wandb.Settings(
        mode="shared" if shared else "online",
        x_label=args.phase if shared else None,
        x_primary=not worker,
        x_update_finish_state=not worker,
    )
    start, stop = (
        EPOCHS // 2 if resume else 0,
        EPOCHS // 2 if args.phase == "first" else EPOCHS,
    )
    wandb.login(verify=True)
    before = time.perf_counter()
    with wandb.init(
        project=args.project,
        entity=args.entity,
        id=args.id,
        dir=str(directory),
        name=f"{args.client.upper()} - {scenario}",
        group=scenario,
        job_type="train",
        config={"learning_rate": LR, "epochs": EPOCHS, "model": "linear"},
        resume="must" if resume else None,
        settings=settings,
    ) as run:
        initial_step = run.step if resume else None
        if resume and not run.resumed:
            raise RuntimeError(
                f"Incorrect resume: resumed={run.resumed}, step={initial_step}"
            )
        if shared:
            (directory / "ready").touch()
            wait_for(root / ("primary" if worker else "worker") / "ready")
        ready = time.perf_counter()
        weights = train(run, rank=int(worker), start=start, stop=stop, weights=weights)
        logged = time.perf_counter()
        if args.phase == "first":
            checkpoint.write_text(json.dumps(weights))
        if args.phase == "primary":
            wait_for(root / "worker" / "done")
        if not worker:
            run.summary.update({"epochs_completed": stop, "target_weight": 3.0})
    finished = time.perf_counter()
    (directory / "done").touch()
    result = dict(
        client=args.client,
        phase=args.phase,
        id=args.id,
        start=start,
        stop=stop,
        weight=weights[0],
        bias=weights[1],
        initial_step=initial_step,
        init_s=ready - before,
        train_s=logged - ready,
        finish_s=finished - logged,
    )
    (directory / "result.json").write_text(json.dumps(result, indent=2) + "\n")
    sys.stdout.write(json.dumps(result) + "\n")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("client", choices=["sdk", "rofl"])
    parser.add_argument(
        "phase", choices=["continuous", "first", "resume", "primary", "worker"]
    )
    parser.add_argument("--id", required=True)
    parser.add_argument("--entity", required=True)
    parser.add_argument("--project", required=True)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    if not args.id.isalnum():
        parser.error("Use a fresh alphanumeric run ID")
    os.environ.update(
        WANDB_ERROR_REPORTING="false",
        WANDB_CONSOLE="off",
        WANDB_DISABLE_GIT="true",
        WANDB_DISABLE_CODE="true",
        WANDB_X_DISABLE_STATS="true",
        WANDB_X_DISABLE_META="true",
        WANDB_X_SAVE_REQUIREMENTS="false",
        WANDB_X_DISABLE_MACHINE_INFO="true",
        WANDB_HOST="synthetic",
        WANDB_PROGRAM="live.py",
        WANDB_SILENT="true",
    )
    if args.client == "sdk":
        import wandb
    else:
        from . import sync as wandb
    segment(wandb, args)


if __name__ == "__main__":
    main()
