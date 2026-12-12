"""The local Git calls the terminal UI and the CLI commands make, as ports
(docs/design/tui-v0.md, section 3).

Callers code against these types only; ``gitops.GitRepo`` (WBS-14.1) satisfies
``LocalRepo``. The module sits outside ``tui/`` so ``gitops`` and the Typer
commands never import the TUI.
"""

import threading
from collections.abc import Sequence
from dataclasses import dataclass, field
from pathlib import Path
from typing import Protocol


class GitError(Exception):
    """A local Git operation failed. The message is Git's own text, shown unchanged.

    Every ``LocalRepo`` raises this or one of its subclasses below, so a
    screen can catch one type and still tell the cases apart by type, never
    by the message (design section 7).
    """


class GitNotFound(GitError):
    """git cannot be started: it is not installed or not on PATH."""


class GitTimeout(GitError):
    """git ran past its time limit and was stopped."""


class GitCancelled(GitError):
    """The caller set the operation's ``cancel`` event and git was stopped."""


class AuthenticationFailed(GitError):
    """The server refused the credentials of a push, pull or clone, or asked
    for some and none were given. Ask for the secret again and retry."""


class PushRejected(GitError):
    """The push reached the remote, and Git or the remote refused to update a branch.

    ``needs_pull`` is True when the branch moved on the remote (non-fast-forward):
    pulling first fixes it. Otherwise the remote refused, for example a
    protected branch's hook, whose lines are in the message (FR-35).
    """

    def __init__(self, message: str, needs_pull: bool = False) -> None:
        super().__init__(message)
        self.needs_pull = needs_pull


class MergeConflict(GitError):
    """A pull stopped with conflicts: the working copy now has unmerged files
    (``Change.kind == "U"``) to resolve and commit."""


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
    """The working copy at one moment.

    ``branch`` is the current branch, also before its first commit, or
    ``(detached)`` when HEAD is not on a branch; then ``detached`` is True.
    ``merging`` is True while a merge waits to be concluded (MERGE_HEAD
    exists): switching branches fails until it is committed or aborted.
    """

    branch: str
    ahead: int
    behind: int
    changes: tuple[Change, ...]
    detached: bool = False
    merging: bool = False


class LocalRepo(Protocol):
    root: Path
    name: str

    def status(self) -> RepoStatus: ...

    def diff(self, change: Change) -> str: ...

    def stage(self, paths: Sequence[str]) -> None: ...

    def unstage(self, paths: Sequence[str]) -> None: ...

    def commit(self, summary: str, cancel: threading.Event | None = None) -> None:
        """Commit the staged changes. Hooks run, so this can take minutes;
        setting ``cancel`` stops git and raises GitCancelled."""
        ...

    def branches(self) -> tuple[Branch, ...]:
        """The local branches, sorted by name.

        A branch exists once it has a commit, so a new repository lists none
        (``()``) while ``status().branch`` already names the one it is on.
        """
        ...

    def create_branch(self, name: str, start: str | None = None) -> None:
        """Create ``name`` at ``start`` (HEAD when None) and switch to it, like
        ``git switch -c``. Starting from a remote branch makes it the upstream."""
        ...

    def switch(self, name: str) -> None:
        """Switch to the local branch ``name``. A name that exists only on one
        remote creates the local branch that tracks it, as ``git switch`` does."""
        ...

    def push(
        self,
        credentials: Credentials | None = None,
        set_upstream: bool = False,
        cancel: threading.Event | None = None,
    ) -> None:
        """Push the current branch to its upstream. With ``set_upstream``, push
        it to ``origin`` under the same name and make that its upstream.

        Raises AuthenticationFailed, PushRejected, GitTimeout or GitCancelled
        for those cases, else GitError. Setting ``cancel`` (on Esc, on quit)
        stops git within a fraction of a second: a thread worker cannot be
        stopped otherwise.
        """
        ...

    def pull(
        self, credentials: Credentials | None = None, cancel: threading.Event | None = None
    ) -> None:
        """Pull the current branch from its upstream, as ``git pull`` does.

        Raises AuthenticationFailed, MergeConflict, GitTimeout or
        GitCancelled for those cases, else GitError. ``cancel`` as for ``push``.
        """
        ...
