from __future__ import annotations

import os
import subprocess
import sys

import pytest

SHOW_VERBOSITY = "import os, nexalware_agentos; print(os.environ['GRPC_VERBOSITY'])"


def verbosity_after_import(set_by_user: str | None) -> str:
    env = {k: v for k, v in os.environ.items() if k != "GRPC_VERBOSITY"}
    if set_by_user is not None:
        env["GRPC_VERBOSITY"] = set_by_user
    done = subprocess.run(
        [sys.executable, "-c", SHOW_VERBOSITY],
        env=env,
        check=True,
        capture_output=True,
        text=True,
    )
    return done.stdout.strip()


def test_grpc_info_lines_are_hidden_so_they_do_not_look_like_crashes() -> None:
    assert verbosity_after_import(None) == "ERROR"


@pytest.mark.parametrize("chosen", ["DEBUG", "INFO"])
def test_a_grpc_verbosity_the_person_sets_is_kept(chosen: str) -> None:
    assert verbosity_after_import(chosen) == chosen
