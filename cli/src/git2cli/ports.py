"""The local Git calls the terminal UI and the CLI commands make, as ports
(docs/design/tui-v0.md, section 3).

Callers code against these types only. Abdullah's ``gitops`` (WBS-14.1) will
satisfy ``LocalRepo``; until then ``localgit.GitCliRepo`` stands in. The module
sits outside ``tui/`` so ``gitops`` and the Typer commands never import the TUI.
"""

from collections.abc import Sequence
from dataclasses import dataclass
from pathlib import Path
from typing import Protocol


class GitError(Exception):
    """A local Git operation failed. The message is Git's own text, shown unchanged.

    Every ``LocalRepo`` raises this and only this, so screens catch one type:
    ``gitops`` wraps GitPython's ``GitCommandError`` in it.
    """


@dataclass(frozen=True)
class Change:
    """One changed file of the working tree.

    ``kind`` is one letter: M modified, A added, D deleted, R renamed,
    C copied, T type changed, U unmerged (conflict), ? untracked.
    ``orig_path`` is the old path of a rename or copy, else None.
    """

    path: str
    kind: str
    staged: bool
    unstaged: bool
    orig_path: str | None = None

    @property
    def paths(self) -> tuple[str, ...]:
        """The paths to unstage. A rename stages the old path's deletion too;
        a copy leaves its source untouched."""
        if self.kind == "R" and self.orig_path:
            return (self.orig_path, self.path)
        return (self.path,)


@dataclass(frozen=True)
class RepoStatus:
    branch: str
    ahead: int
    behind: int
    changes: tuple[Change, ...]


class LocalRepo(Protocol):
    root: Path
    name: str

    def status(self) -> RepoStatus: ...

    def diff(self, change: Change) -> str: ...

    def stage(self, paths: Sequence[str]) -> None: ...

    def unstage(self, paths: Sequence[str]) -> None: ...

    def commit(self, summary: str) -> None: ...
