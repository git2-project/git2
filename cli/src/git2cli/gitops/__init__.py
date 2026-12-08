"""Local Git for the ``git2`` command and the terminal UI (WBS-14.1).

Both go through this package, so ``git2 commit`` and the TUI's commit cannot
behave differently (docs/design/tui-v0.md, section 3). ``GitRepo`` satisfies
``ports.LocalRepo``; every failure is a ``ports.GitError``, or one of its
subclasses there, carrying Git's own message.
"""

from git2cli.gitops.repo import GitRepo, clone
from git2cli.ports import GitNotFound

__all__ = ["GitNotFound", "GitRepo", "clone"]
