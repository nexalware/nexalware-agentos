"""Print the wheel platform tag for bundled engine binaries built for GOOS/GOARCH."""

import os
import platform
import sys

TAGS = {
    ("darwin", "arm64"): "macosx_12_0_arm64",
    ("darwin", "amd64"): "macosx_12_0_x86_64",
    ("linux", "arm64"): "manylinux_2_17_aarch64.musllinux_1_1_aarch64",
    ("linux", "amd64"): "manylinux_2_17_x86_64.musllinux_1_1_x86_64",
    ("windows", "amd64"): "win_amd64",
    ("windows", "arm64"): "win_arm64",
}

MACHINES = {"x86_64": "amd64", "amd64": "amd64", "arm64": "arm64", "aarch64": "arm64"}


def main() -> None:
    """Print the tag for GOOS/GOARCH, defaulting to this machine."""
    goos = os.environ.get("GOOS") or sys.platform.replace("win32", "windows")
    goarch = os.environ.get("GOARCH") or MACHINES.get(platform.machine().lower(), "")
    tag = TAGS.get((goos, goarch))
    if tag is None:
        sys.exit(f"no wheel platform tag for {goos}/{goarch}")
    print(tag)


if __name__ == "__main__":
    main()
