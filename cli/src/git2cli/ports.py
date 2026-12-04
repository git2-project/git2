"""The local Git calls the terminal UI and the CLI commands make, as ports
(docs/design/tui-v0.md, section 3).

Callers code against these types only; ``gitops.GitRepo`` (WBS-14.1) satisfies
``LocalRepo``. The module sits outside ``tui/`` so ``gitops`` and the Typer
commands never import the TUI.
"""

from collections.abc import Sequence
from dataclasses import dataclass, field
from pathlib import Path
from typing import Protocol


class GitError(Exception):
    """A local Git operation failed. The message is Git's own text, shown unchanged.

    Every ``LocalRepo`` raises this and only this, so screens catch one type.
    """


@dataclass(frozen=True)
class Credentials:
    """Who a push, pull or clone signs in as: a git2 username and its secret.

    The secret is the account password today, and a personal access token once
    git2#63 lands. It is given to one network operation and kept nowhere
    (design section 6); ``repr`` leaves it out so it cannot reach a log.
    """

    username: str
    secret: str = field(repr=False)

    def __post_init__(self) -> None:
        # Git's credential protocol is one ``key=value`` per line, so a line
        # break would end the value early and inject the rest as another key.
        for value in (self.username, self.secret):
            if any(char in value for char in "\n\r\0"):
                raise ValueError("a username or secret cannot contain a line break or NUL")


@dataclass(frozen=True)
class Branch:
    """A local branch.

    ``upstream`` is the remote-tracking branch it follows (``origin/main``),
    or None. ``ahead`` and ``behind`` count commits against it; both are 0
    without an upstream or when the upstream is gone from the remote.
    """

    name: str
    current: bool
    upstream: str | None = None
    ahead: int = 0
    behind: int = 0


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

    def branches(self) -> tuple[Branch, ...]:
        """The local branches, sorted by name."""
        ...

    def create_branch(self, name: str, start: str | None = None) -> None:
        """Create ``name`` at ``start`` (HEAD when None) and switch to it, like
        ``git switch -c``. Starting from a remote branch makes it the upstream."""
        ...

    def switch(self, name: str) -> None:
        """Switch to the local branch ``name``. A name that exists only on one
        remote creates the local branch that tracks it, as ``git switch`` does."""
        ...

    def push(self, credentials: Credentials | None = None, set_upstream: bool = False) -> None:
        """Push the current branch to its upstream. With ``set_upstream``, push
        it to ``origin`` under the same name and make that its upstream."""
        ...

    def pull(self, credentials: Credentials | None = None) -> None:
        """Pull the current branch from its upstream, as ``git pull`` does."""
        ...
