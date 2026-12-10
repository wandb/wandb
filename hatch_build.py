import dataclasses
import importlib.util
import os
import pathlib
import platform
import re
import shutil
import sys
import sysconfig
from typing import Any

from hatchling.builders.hooks.plugin.interface import BuildHookInterface
from typing_extensions import override

# A small hack to allow importing build scripts from the source tree.
sys.path.insert(0, str(pathlib.Path(__file__).parent))
from core import hatch as hatch_core
from symon import hatch as hatch_symon

# Import arrow-rs-wrapper hatch module dynamically
_arrow_rs_wrapper_hatch_path = (
    pathlib.Path(__file__).parent / "parquet-rust-wrapper" / "hatch.py"
)
_spec = importlib.util.spec_from_file_location(
    "hatch_arrow_rs_wrapper", _arrow_rs_wrapper_hatch_path
)
hatch_arrow_rs_wrapper = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(hatch_arrow_rs_wrapper)

# Necessary inputs for releases.
_WANDB_RELEASE_COMMIT = "WANDB_RELEASE_COMMIT"

# Flags useful for test and debug builds.
_WANDB_BUILD_COVERAGE = "WANDB_BUILD_COVERAGE"
_WANDB_BUILD_GORACEDETECT = "WANDB_BUILD_GORACEDETECT"

# Other build options.
_WANDB_BUILD_SKIP_WANDB_SYMON = "WANDB_BUILD_SKIP_WANDB_SYMON"
# The name of WANDB_BUILD_SKIP_WANDB_SYMON before wandb-xpu became wandb-symon.
_WANDB_BUILD_SKIP_WANDB_XPU = "WANDB_BUILD_SKIP_WANDB_XPU"
_WANDB_ENABLE_CGO = "WANDB_ENABLE_CGO"


class CustomBuildHook(BuildHookInterface):
    @override
    def initialize(self, version: str, build_data: dict[str, Any]) -> None:
        if self.target_name == "wheel":
            self._prepare_wheel(build_data)

    def _prepare_wheel(self, build_data: dict[str, Any]) -> None:
        build_data["tag"] = f"py3-none-{self._get_platform_tag()}"

        artifacts: list[str] = build_data["artifacts"]
        artifacts.extend(self._build_wandb_core())
        artifacts.extend(self._build_arrow_rs_wrapper())
        if self._include_wandb_symon():
            artifacts.extend(self._build_wandb_symon())

    def _get_platform_tag(self) -> str:
        """Returns the platform tag for the current platform."""
        # Replace dots, spaces and dashes with underscores following
        # https://packaging.python.org/en/latest/specifications/platform-compatibility-tags/#platform-tag
        platform_tag = re.sub("[-. ]", "_", sysconfig.get_platform())

        # On macOS versions >=11, pip expects the minor version to be 0:
        #   https://github.com/pypa/packaging/issues/435
        #
        # You can see the list of tags that pip would support on your machine
        # using `pip debug --verbose`. On my macOS, get_platform() returns
        # 14.1, but `pip debug --verbose` reports only these py3 tags with 14:
        #
        # * py3-none-macosx_14_0_arm64
        # * py3-none-macosx_14_0_universal2
        #
        # We do this remapping here because otherwise, it's possible for `pip wheel`
        # to successfully produce a wheel that you then cannot `pip install` on the
        # same machine.
        #
        # Accept both macosx_<major>_<minor>_<arch> and macosx_<major>_<arch>.
        macos_match = re.fullmatch(r"macosx_(\d+)(?:_(\d+))?_(\w+)", platform_tag)
        if macos_match:
            major = int(macos_match.group(1))
            arch = macos_match.group(3)
            if major >= 11:
                platform_tag = f"macosx_{major}_0_{arch}"

        return platform_tag

    def _include_wandb_symon(self) -> bool:
        """Returns whether we should produce a wheel with wandb-symon."""
        return not (
            _get_env_bool(_WANDB_BUILD_SKIP_WANDB_SYMON, default=False)
            or _get_env_bool(_WANDB_BUILD_SKIP_WANDB_XPU, default=False)
        )

    def _get_and_require_cargo_binary(self) -> pathlib.Path:
        cargo = shutil.which("cargo")

        # If not in PATH, try the standard Rust installation location
        if not cargo:
            home = pathlib.Path.home()
            cargo_path = home / ".cargo" / "bin" / "cargo"
            if cargo_path.exists():
                cargo = str(cargo_path)

        if not cargo:
            self.app.abort(
                "Did not find the 'cargo' binary. You need Rust to build wandb"
                " from source. See https://www.rust-lang.org/tools/install.",
            )
            raise AssertionError("unreachable")

        return pathlib.Path(cargo)

    def _build_wandb_symon(self) -> list[str]:
        output = pathlib.Path("wandb", "bin", "wandb-symon")
        if self._target_platform().goos == "windows":
            output = output.with_suffix(".exe")
        if _has_cached_rust_binary(output):
            return [output.as_posix()]

        self.app.display_waiting("Building wandb-symon Rust binary...")
        hatch_symon.build_wandb_symon(
            cargo_binary=self._get_and_require_cargo_binary(),
            output_path=output,
            target_triple=self._target_platform().rust_target,
        )

        return [output.as_posix()]

    def _build_arrow_rs_wrapper(self) -> list[str]:
        """Build the arrow-rs-wrapper dynamic library."""
        plat = self._target_platform()

        if plat.goos == "windows":
            lib_name = "rust_parquet_ffi.dll"
        elif plat.goos == "darwin":
            lib_name = "librust_parquet_ffi.dylib"
        else:
            lib_name = "librust_parquet_ffi.so"

        output = pathlib.Path("wandb", "bin", lib_name)
        if _has_cached_rust_binary(output):
            return [output.as_posix()]

        self.app.display_waiting("Building arrow-rs-wrapper Rust library...")
        hatch_arrow_rs_wrapper.build_arrow_rs_wrapper(
            cargo_binary=self._get_and_require_cargo_binary(),
            output_path=output,
            target_triple=plat.rust_target,
        )

        return [output.as_posix()]

    def _git_commit_sha(self) -> str:
        import subprocess

        src_dir = pathlib.Path(__file__).parent

        try:
            return (
                subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=src_dir)
                .decode("utf-8")
                .strip()
            )
        except Exception:
            return ""

    def _build_wandb_core(self) -> list[str]:
        output = pathlib.Path("wandb", "bin", "wandb-core")

        with_coverage = _get_env_bool(_WANDB_BUILD_COVERAGE, default=False)
        with_race_detection = _get_env_bool(_WANDB_BUILD_GORACEDETECT, default=False)
        plat = self._target_platform()

        # Android needs cgo: purego's dlopen and Go's DNS resolver use libc.
        with_cgo = (
            _get_env_bool(_WANDB_ENABLE_CGO, default=False) or plat.goos == "android"
        )

        self.app.display_waiting("Building wandb-core Go binary...")
        hatch_core.build_wandb_core(
            go_binary=self._get_and_require_go_binary(),
            output_path=output,
            with_code_coverage=with_coverage,
            with_race_detection=with_race_detection,
            with_cgo=with_cgo,
            wandb_commit_sha=os.getenv(_WANDB_RELEASE_COMMIT) or self._git_commit_sha(),
            target_system=plat.goos,
            target_arch=plat.goarch,
        )

        # NOTE: as_posix() is used intentionally. Hatch expects forward slashes
        # even on Windows.
        return [output.as_posix()]

    def _get_and_require_go_binary(self) -> pathlib.Path:
        go = shutil.which("go")

        if not go:
            self.app.abort(
                "Did not find the 'go' binary. You need Go to build wandb"
                " from source. See https://go.dev/doc/install.",
            )
            raise AssertionError("unreachable")

        return pathlib.Path(go)

    def _target_platform(self) -> "TargetPlatform":
        """Returns the platform we're building for (for cross-compilation)."""
        # Checking sysconfig.get_platform() is the "standard" way of getting the
        # target platform in Python cross-compilation. Build tools like
        # cibuildwheel control its output by setting the undocumented
        # _PYTHON_HOST_PLATFORM environment variable which is also a good way
        # of manually testing this function.
        plat = sysconfig.get_platform()
        if target := _parse_target_platform(
            plat,
            is_musl=_is_musl_host(),
            is_android=_is_android_host(),
        ):
            return target

        self.app.display_warning(
            f"Failed to parse sysconfig.get_platform() ({plat}); disabling"
            " cross-compilation.",
        )

        system = platform.system().lower()
        goos = system if system in ("windows", "darwin", "linux") else ""

        goarch = _to_goarch(platform.machine().lower())

        return TargetPlatform(
            goos=goos,
            goarch=goarch,
            rust_target=_to_rust_target(goos, goarch, is_musl=_is_musl_host()),
        )


def _has_cached_rust_binary(output: pathlib.Path) -> bool:
    """Use a restored binary only when the test-wheel job found an exact cache hit."""
    return (
        _get_env_bool("WANDB_TEST_USE_CACHED_RUST", default=False) and output.is_file()
    )


def _get_env_bool(name: str, default: bool) -> bool:
    """Returns the value of a boolean environment variable."""
    value = os.getenv(name)

    if value is None:
        return default
    elif value.lower() in ("1", "true"):
        return True
    elif value.lower() in ("0", "false"):
        return False
    else:
        raise ValueError(
            f"Environment variable '{name}' has invalid value '{value}'"
            " expected one of {1,true,0,false}."
        )


@dataclasses.dataclass(frozen=True)
class TargetPlatform:
    goos: str
    goarch: str
    rust_target: str | None


def _parse_target_platform(
    platform_name: str,
    *,
    is_musl: bool,
    is_android: bool,
) -> TargetPlatform | None:
    """Parse a Python platform name into Go and Rust compiler targets."""
    platform_name = platform_name.lower()

    if platform_name.startswith("macosx-"):
        goos = "darwin"
    elif platform_name.startswith("win-"):
        goos = "windows"
    elif platform_name.startswith("linux-"):
        # Termux's Python reports linux-<arch> like any other Linux build.
        goos = "android" if is_android else "linux"
    elif platform_name.startswith(("manylinux_", "musllinux_")):
        goos = "linux"
    else:
        return None

    goarch = _platform_goarch(platform_name)
    if not goarch:
        return None

    # The platform name is authoritative about libc when it mentions one.
    if platform_name.startswith("musllinux_"):
        is_musl = True
    elif platform_name.startswith("manylinux_"):
        is_musl = False

    return TargetPlatform(
        goos=goos,
        goarch=goarch,
        rust_target=_to_rust_target(goos, goarch, is_musl=is_musl),
    )


def _to_rust_target(goos: str, goarch: str, *, is_musl: bool) -> str | None:
    """Returns the Rust target triple, or None to build for the host."""
    rust_arch = {
        "amd64": "x86_64",
        "arm64": "aarch64",
    }.get(goarch)
    if not rust_arch:
        return None

    if goos == "darwin":
        return f"{rust_arch}-apple-darwin"
    if goos == "windows":
        return f"{rust_arch}-pc-windows-msvc"
    if goos == "linux":
        libc = "musl" if is_musl else "gnu"
        return f"{rust_arch}-unknown-linux-{libc}"
    if goos == "android":
        return f"{rust_arch}-linux-android"
    return None


def _platform_goarch(platform_name: str) -> str:
    arch_match = re.search(
        r"(?:-|_)(aarch64|arm64|x86_64|amd64)$",
        platform_name,
    )
    return _to_goarch(arch_match.group(1)) if arch_match else ""


def _is_musl_host() -> bool:
    return any(pathlib.Path("/lib").glob("ld-musl-*.so.1"))


def _is_android_host() -> bool:
    return "android" in (sysconfig.get_config_var("HOST_GNU_TYPE") or "")


def _to_goarch(arch: str) -> str:
    """Returns a valid GOARCH value or the empty string."""
    return {
        # amd64 synonyms
        "amd64": "amd64",
        "x86_64": "amd64",
        # arm64 synonyms
        "arm64": "arm64",
        "aarch64": "arm64",
    }.get(arch, "")
