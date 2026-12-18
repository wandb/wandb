"""Builds wandb-core."""

from __future__ import annotations

import os
import pathlib
import shutil
import subprocess
from collections.abc import Mapping


def build_wandb_core(
    go_binary: pathlib.Path,
    output_path: pathlib.PurePath,
    with_code_coverage: bool,
    with_race_detection: bool,
    with_cgo: bool,
    wandb_commit_sha: str | None,
    target_system,
    target_arch,
    with_cloud_references: bool = True,
) -> None:
    """Builds the wandb-core Go module.

    Args:
        go_binary: Path to the Go binary, which must exist.
        output_path: The path where to output the binary, relative to the
            workspace root.
        with_code_coverage: Whether to build the binary with code coverage
            support, using `go build -cover`.
        with_race_detection: Whether to build the binary with race detection
            enabled, using `go build -race`.
        with_cgo: Whether to build the binary with CGO enabled.
        wandb_commit_sha: The Git commit hash we're building from, if this
            is the https://github.com/wandb/wandb repository. Otherwise, an
            empty string.
        target_system: The target operating system (GOOS) or an empty string
            to use the current OS.
        target_arch: The target architecture (GOARCH) or an empty string
            to use the current architecture.
        with_cloud_references: Include cloud artifact reference downloads and
            remote TensorBoard storage drivers.
    """
    # The `disable_grpc_modules` build tag reduces binary size by ~12MB.
    # Without it, cloud.google.com/go/storage transitively includes test
    # dependencies (grpc/stats/opentelemetry.test) that pull in the entire
    # envoyproxy/go-control-plane package.
    #
    # The `grpcnotrace` build tag keeps golang.org/x/net/trace out of gRPC.
    # Azure Blob Storage pulls in Arrow. Use Go's existing JSON encoder
    # there instead of linking a second one (github.com/goccy/go-json).
    build_tags = "disable_grpc_modules grpcnotrace arrow_json_stdlib"
    if not with_cloud_references:
        build_tags += " wandb_no_cloud_references"
    coverage_flags = ["-cover"] if with_code_coverage else []
    race_detect_flags = ["-race"] if with_race_detection else []
    output_flags = ["-o", str(".." / output_path)]

    ld_flags = [f"-ldflags={_go_linker_flags(wandb_commit_sha=wandb_commit_sha)}"]

    vendor_flags = ["-mod=vendor"]

    # We have to invoke Go from the directory with go.mod, hence the
    # paths relative to ./core
    subprocess.check_call(
        [
            str(go_binary),
            "build",
            "-trimpath",
            "-tags",
            build_tags,
            *coverage_flags,
            *race_detect_flags,
            *ld_flags,
            *output_flags,
            *vendor_flags,
            str(pathlib.Path("cmd", "wandb-core", "main.go")),
        ],
        cwd="./core",
        env=_go_env(
            with_cgo=with_cgo,
            with_race_detection=with_race_detection,
            target_system=target_system,
            target_arch=target_arch,
        ),
    )
    # Race detection requires CGO enabled, so the external linker
    # is used and produces valid ELF version sections which should not be modified.
    if not with_cgo and not with_race_detection:
        _strip_dynamic_elf_metadata(output_path, target_system)


def _strip_dynamic_elf_metadata(
    binary_path: pathlib.PurePath,
    target_system: str,
) -> None:
    """Fix Go ELF metadata that breaks auditwheel on manylinux.

    Go's internal linker (CGO_ENABLED=0) writes .gnu.version_r and
    .gnu.version with sh_type=PROGBITS instead of the correct
    SHT_GNU_verneed/SHT_GNU_versym, crashing pyelftools'
    iter_versions() during auditwheel repair.

    This is only called for non-CGO builds since it uses Go's internal linker.
    """
    if target_system != "linux":
        return

    objcopy = shutil.which("objcopy")
    if objcopy is None:
        return

    try:
        subprocess.check_call(
            [
                objcopy,
                "--remove-section",
                ".gnu.version_r",
                "--remove-section",
                ".gnu.version",
                str(binary_path),
            ],
        )
    except subprocess.CalledProcessError:
        pass


def _go_linker_flags(wandb_commit_sha: str | None) -> str:
    """Returns linker flags for the Go binary as a string."""
    flags = [
        "-s",  # Omit the symbol table and debug info.
        "-w",  # Omit the DWARF symbol table.
        # Set the Git commit variable in the main package.
        "-X",
        f"main.commit={wandb_commit_sha or 'unknown'}",
    ]

    return " ".join(flags)


def _go_env(
    with_cgo: bool,
    with_race_detection: bool,
    target_system: str,
    target_arch: str,
) -> Mapping[str, str]:
    env = os.environ.copy()

    env["GOOS"] = target_system
    env["GOARCH"] = target_arch

    # CGO can be enabled if, for example, FIPS compliance is required, as it
    # relies on being able to load SSL libraries dynamically - and therefore
    # building with CGO_ENABLED=1.
    # See https://github.com/wandb/wandb/issues/10131.
    env["CGO_ENABLED"] = "1" if with_cgo else "0"

    if with_race_detection:
        # Crash if a race is detected. The default behavior is to print
        # to stderr and continue.
        env["GORACE"] = "halt_on_error=1"
        # -race requires cgo.
        env["CGO_ENABLED"] = "1"

    return env
