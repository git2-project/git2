"""Shared setup for the gitops tests: real repositories, no network."""

from pathlib import Path

import pytest

from ..tui.gitrepo import git


@pytest.fixture(autouse=True)
def isolated_git_config(tmp_path_factory, monkeypatch) -> Path:
    """Git runs without the machine's global and system config.

    That config can hold credential helpers, ``core.hooksPath``, ``autocrlf``
    or ``pull.rebase``, any of which would change what these tests see. The
    identity comes from the environment, so clones can commit too.
    """
    config = tmp_path_factory.mktemp("git-home") / "gitconfig"
    config.write_text("")
    monkeypatch.setenv("GIT_CONFIG_GLOBAL", str(config))
    monkeypatch.setenv("GIT_CONFIG_NOSYSTEM", "1")
    for role in ("AUTHOR", "COMMITTER"):
        monkeypatch.setenv(f"GIT_{role}_NAME", "Ada")
        monkeypatch.setenv(f"GIT_{role}_EMAIL", "ada@example.com")
    return config


def make_remote(source: Path) -> Path:
    """A bare repository next to ``source``, with ``source`` pushed to it as
    ``origin`` and ``main`` tracking ``origin/main``."""
    bare = source.parent / f"{source.name}.git"
    git(source.parent, "init", "-q", "--bare", "-b", "main", str(bare))
    git(source, "remote", "add", "origin", str(bare))
    git(source, "push", "-q", "-u", "origin", "main")
    return bare


def install_hook(git_dir: Path, name: str, body: str) -> None:
    hook = git_dir / "hooks" / name
    hook.write_text("#!/bin/sh\n" + body)
    hook.chmod(0o755)


def commit_file(repo: Path, path: str, text: str, message: str) -> None:
    (repo / path).write_text(text)
    git(repo, "add", "--", path)
    git(repo, "commit", "-q", "-m", message)
