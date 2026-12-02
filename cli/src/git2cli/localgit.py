"""A ``LocalRepo`` that runs the ``git`` command.

Stand-in until Abdullah's ``gitops`` (WBS-14.1) exists; the TUI only sees the
``LocalRepo`` port, so the swap touches no screen code.

Status comes from ``git status --porcelain=v2 -z --branch``, the format Git
documents for scripts (git-scm.com/docs/git-status, "Porcelain Format
Version 2"). It is split on NUL and spaces, so paths with spaces or non-ASCII
names are read as they are, with no quoting to undo.
"""

import os
import subprocess
from collections.abc import Sequence
from pathlib import Path

from git2cli.ports import Change, GitError, RepoStatus

# Bounds every git call: a hung hook or a huge repository must not freeze the UI.
GIT_TIMEOUT_SECONDS = 30
# A commit runs the repository's hooks (linters, tests), so it gets longer.
COMMIT_TIMEOUT_SECONDS = 300
# The diff pane is for reading, not for paging through a generated file.
MAX_DIFF_LINES = 5000


def _run(
    root: Path, *args: str, ok_codes: tuple[int, ...] = (0,), timeout: float | None = None
) -> str:
    # GIT_TERMINAL_PROMPT=0: Git must never prompt on the full-screen terminal.
    env = {**os.environ, "GIT_TERMINAL_PROMPT": "0"}
    limit = GIT_TIMEOUT_SECONDS if timeout is None else timeout
    try:
        result = subprocess.run(
            ["git", "-C", str(root), *args],
            # Git and its hooks must never read the terminal the TUI is drawing on.
            stdin=subprocess.DEVNULL,
            capture_output=True,
            text=True,
            errors="replace",
            env=env,
            timeout=limit,
            check=False,
        )
    except subprocess.TimeoutExpired as expired:
        raise GitError(f"git {args[0]} took longer than {limit:g} s and was stopped") from expired
    if result.returncode not in ok_codes:
        raise GitError((result.stderr or result.stdout).strip() or f"git {args[0]} failed")
    return result.stdout


def _kind(xy: str) -> str:
    index, worktree = xy[0], xy[1]
    return index if index != "." else worktree


def parse_status(raw: str) -> RepoStatus:
    """Parse ``git status --porcelain=v2 -z --branch`` output."""
    branch, ahead, behind = "", 0, 0
    changes: list[Change] = []
    entries = iter(raw.split("\0"))
    for entry in entries:
        if entry.startswith("# branch.head "):
            branch = entry.removeprefix("# branch.head ")
        elif entry.startswith("# branch.ab "):
            plus, minus = entry.removeprefix("# branch.ab ").split(" ")
            ahead, behind = int(plus.removeprefix("+")), int(minus.removeprefix("-"))
        elif entry.startswith("1 "):
            fields = entry.split(" ", 8)
            xy = fields[1]
            changes.append(Change(fields[8], _kind(xy), xy[0] != ".", xy[1] != "."))
        elif entry.startswith("2 "):
            fields = entry.split(" ", 9)
            xy = fields[1]
            orig_path = next(entries)  # -z puts the old path in its own entry
            changes.append(Change(fields[9], _kind(xy), xy[0] != ".", xy[1] != ".", orig_path))
        elif entry.startswith("u "):
            changes.append(Change(entry.split(" ", 10)[10], "U", False, True))
        elif entry.startswith("? "):
            changes.append(Change(entry.removeprefix("? "), "?", False, True))
    return RepoStatus(branch, ahead, behind, tuple(changes))


class GitCliRepo:
    def __init__(self, root: Path) -> None:
        self.root = root
        self.name = root.name

    @classmethod
    def discover(cls, start: Path) -> "GitCliRepo | None":
        """The repository containing ``start``, or None outside one."""
        try:
            top = _run(start, "rev-parse", "--show-toplevel").strip()
        except GitError:
            return None
        return cls(Path(top))

    def _has_head(self) -> bool:
        return _run(self.root, "rev-parse", "--verify", "-q", "HEAD", ok_codes=(0, 1)) != ""

    def status(self) -> RepoStatus:
        return parse_status(
            _run(self.root, "status", "--porcelain=v2", "-z", "--branch", "--untracked-files=all")
        )

    def diff(self, change: Change) -> str:
        if change.kind == "?":
            # Exit code 1 means "there are differences", which is always true here.
            text = _run(
                self.root, "diff", "--no-index", "--", os.devnull, change.path, ok_codes=(0, 1)
            )
        elif self._has_head():
            # -M with both paths shows a rename as one, not as a new file.
            text = _run(self.root, "diff", "-M", "HEAD", "--", *change.paths)
        else:
            text = _run(self.root, "diff", "--cached", "--", change.path) + _run(
                self.root, "diff", "--", change.path
            )
        lines = text.splitlines()
        if len(lines) > MAX_DIFF_LINES:
            lines = [*lines[:MAX_DIFF_LINES], f"... {len(lines) - MAX_DIFF_LINES} more lines"]
        return "\n".join(lines)

    def stage(self, paths: Sequence[str]) -> None:
        _run(self.root, "add", "-A", "--", *paths)

    def unstage(self, paths: Sequence[str]) -> None:
        if self._has_head():
            _run(self.root, "restore", "--staged", "--", *paths)
        else:
            _run(self.root, "rm", "--cached", "-r", "-q", "--", *paths)

    def commit(self, summary: str) -> None:
        _run(self.root, "commit", "-q", "-m", summary, timeout=COMMIT_TIMEOUT_SECONDS)
