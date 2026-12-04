"""``GitRepo``, the working copy behind the ``LocalRepo`` port, and ``clone``."""

import os
from collections.abc import Sequence
from pathlib import Path

from git2cli.gitops.parse import BRANCH_FORMAT, parse_branches, parse_status
from git2cli.gitops.process import GitNotFound, credential_config, run
from git2cli.ports import Branch, Change, Credentials, GitError, RepoStatus

# Bounds every local git call: a hung hook or a huge repository must not freeze the UI.
GIT_TIMEOUT_SECONDS = 30
# A commit runs the repository's hooks (linters, tests), so it gets longer.
COMMIT_TIMEOUT_SECONDS = 300
# Push, pull and clone move a whole repository over the network, which takes
# minutes on a slow link. The bound is for a hung hook or server; git2's
# gateway already cuts a Git request that stays idle for 5 minutes (git2#58).
NETWORK_TIMEOUT_SECONDS = 30 * 60
# The diff pane is for reading, not for paging through a generated file.
MAX_DIFF_LINES = 5000
# The remote that ``push(set_upstream=True)`` pushes to; ``git2 clone`` names it so.
DEFAULT_REMOTE = "origin"


def _refuse_option(value: str, what: str) -> None:
    # A name or URL from the user is passed as an argument; one that starts
    # with "-" would be read as an option instead.
    if value.startswith("-"):
        raise GitError(f"{what} cannot start with '-': {value}")


class GitRepo:
    """A working copy, by its top-level directory.

    Every call starts its own git process and the object holds nothing but
    the path, so the terminal UI's thread workers may call it at the same time.
    """

    def __init__(self, root: Path) -> None:
        self.root = root
        self.name = root.name

    @classmethod
    def discover(cls, start: Path) -> "GitRepo | None":
        """The working copy containing ``start``, or None outside one.

        Raises GitNotFound when git cannot be started, so that is not
        mistaken for "not a repository".
        """
        try:
            top = run(start, ["rev-parse", "--show-toplevel"], timeout=GIT_TIMEOUT_SECONDS)
        except GitNotFound:
            raise
        except GitError:
            return None
        return cls(Path(top.strip()))

    def _git(
        self, *args: str, timeout: float | None = None, ok_codes: tuple[int, ...] = (0,)
    ) -> str:
        limit = GIT_TIMEOUT_SECONDS if timeout is None else timeout
        return run(self.root, args, timeout=limit, ok_codes=ok_codes)

    def _network(self, *args: str, credentials: Credentials | None) -> None:
        config, env = credential_config(credentials)
        run(self.root, args, timeout=NETWORK_TIMEOUT_SECONDS, config=config, env=env)

    def _has_head(self) -> bool:
        return self._git("rev-parse", "--verify", "-q", "HEAD", ok_codes=(0, 1)) != ""

    def status(self) -> RepoStatus:
        return parse_status(
            self._git("status", "--porcelain=v2", "-z", "--branch", "--untracked-files=all")
        )

    def diff(self, change: Change) -> str:
        if change.kind == "?":
            # Exit code 1 means "there are differences", which is always true here.
            text = self._git("diff", "--no-index", "--", os.devnull, change.path, ok_codes=(0, 1))
        elif self._has_head():
            # -M with both paths shows a rename as one, not as a new file.
            text = self._git("diff", "-M", "HEAD", "--", *change.paths)
        else:
            text = self._git("diff", "--cached", "--", change.path) + self._git(
                "diff", "--", change.path
            )
        lines = text.splitlines()
        if len(lines) > MAX_DIFF_LINES:
            lines = [*lines[:MAX_DIFF_LINES], f"... {len(lines) - MAX_DIFF_LINES} more lines"]
        return "\n".join(lines)

    def stage(self, paths: Sequence[str]) -> None:
        self._git("add", "-A", "--", *paths)

    def unstage(self, paths: Sequence[str]) -> None:
        if self._has_head():
            self._git("restore", "--staged", "--", *paths)
        else:
            self._git("rm", "--cached", "-r", "-q", "--", *paths)

    def commit(self, summary: str) -> None:
        self._git("commit", "-q", "-m", summary, timeout=COMMIT_TIMEOUT_SECONDS)

    def branches(self) -> tuple[Branch, ...]:
        return parse_branches(self._git("for-each-ref", f"--format={BRANCH_FORMAT}", "refs/heads/"))

    def create_branch(self, name: str, start: str | None = None) -> None:
        _refuse_option(name, "a branch name")
        if start is None:
            self._git("switch", "-q", "-c", name)
        else:
            _refuse_option(start, "a start point")
            self._git("switch", "-q", "-c", name, start)

    def switch(self, name: str) -> None:
        _refuse_option(name, "a branch name")
        self._git("switch", "-q", name)

    def push(self, credentials: Credentials | None = None, set_upstream: bool = False) -> None:
        if set_upstream:
            self._network("push", "--set-upstream", DEFAULT_REMOTE, "HEAD", credentials=credentials)
        else:
            self._network("push", credentials=credentials)

    def pull(self, credentials: Credentials | None = None) -> None:
        self._network("pull", credentials=credentials)


def clone(url: str, dest: Path, credentials: Credentials | None = None) -> GitRepo:
    """Clone ``url`` into ``dest``, which must not exist or be empty, and
    return the new working copy. The credentials are not stored in it."""
    _refuse_option(url, "a repository URL")
    dest = dest.absolute()
    config, env = credential_config(credentials)
    run(
        Path.cwd(),
        ["clone", "--", url, str(dest)],
        timeout=NETWORK_TIMEOUT_SECONDS,
        config=config,
        env=env,
    )
    return GitRepo(dest)
