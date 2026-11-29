"""The calls the terminal UI makes, as ports (docs/design/tui-v0.md, section 3).

The TUI codes against these Protocols only. Abdullah's ``gitops`` (WBS-14.1)
will satisfy ``LocalRepo``; until then ``localgit.GitCliRepo`` stands in.
"""

from collections.abc import Sequence
from dataclasses import dataclass
from pathlib import Path
from typing import Protocol


@dataclass(frozen=True)
class Change:
    """One changed file of the working tree.

    ``kind`` is one letter: M modified, A added, D deleted, R renamed,
    C copied, T type changed, U unmerged (conflict), ? untracked.
    """

    path: str
    kind: str
    staged: bool
    unstaged: bool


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
