"""Without git on PATH, git2 still imports and starts; a Git operation says
that git is missing."""

import os
import subprocess
import sys
from pathlib import Path

from typer.testing import CliRunner

from git2cli import cli

# Runs in a fresh interpreter, because GitPython looks for git when it is
# first imported.
SCRIPT = """
import sys
from pathlib import Path
from git2cli.gitops import GitNotFound, GitRepo
from git2cli.ports import GitError
try:
    GitRepo.discover(Path.cwd())
except GitNotFound as error:
    print("GitNotFound:", error)
try:
    GitRepo(Path.cwd()).status()
except GitError as error:
    print("GitError:", error)
"""


def without_git() -> dict[str, str]:
    """The environment with PATH holding only the Python interpreter's directory."""
    env = {key: value for key, value in os.environ.items() if key != "GIT_PYTHON_REFRESH"}
    env["PATH"] = str(Path(sys.executable).parent)
    return env


def test_import_works_and_an_operation_says_git_is_missing(tmp_path):
    result = subprocess.run(
        [sys.executable, "-c", SCRIPT],
        cwd=tmp_path,
        env=without_git(),
        capture_output=True,
        text=True,
        timeout=60,
        check=False,
    )

    assert result.returncode == 0, result.stderr
    assert result.stdout.splitlines() == [
        "GitNotFound: git could not be started: install Git and put it on PATH",
        "GitError: git could not be started: install Git and put it on PATH",
    ]


def test_version_works_without_git(tmp_path):
    script = "from git2cli.cli import main; main()"
    result = subprocess.run(
        [sys.executable, "-c", script, "--version"],
        cwd=tmp_path,
        env=without_git(),
        capture_output=True,
        text=True,
        timeout=60,
        check=False,
    )
    assert result.returncode == 0, result.stderr
    assert result.stdout.startswith("git2 ")


def test_the_terminal_ui_opens_without_a_repository_when_git_is_missing(monkeypatch, tmp_path):
    monkeypatch.chdir(tmp_path)
    monkeypatch.setenv("PATH", str(Path(sys.executable).parent))
    opened = []
    monkeypatch.setattr(cli.Git2App, "run", lambda self: opened.append(self))

    result = CliRunner().invoke(cli.app, [])

    assert result.exit_code == 0, result.output
    assert opened[0].local_repo is None
