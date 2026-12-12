"""``GitRepo``, the working copy behind the ``LocalRepo`` port, and ``clone``."""

import contextlib
import dataclasses
import os
import shutil
import stat
import sys
import threading
from collections.abc import Sequence
from pathlib import Path

from git2cli.gitops.parse import (
    BRANCH_FORMAT,
    parse_branches,
    parse_push_rejections,
    parse_status,
)
from git2cli.gitops.process import Output, credential_config, execute, message, run
from git2cli.ports import (
    AuthenticationFailed,
    Branch,
    Change,
    Credentials,
    GitCancelled,
    GitError,
    GitNotFound,
    GitTimeout,
    MergeConflict,
    PushRejected,
    RepoStatus,
)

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
        except (GitNotFound, GitTimeout, GitCancelled):
            raise
        except GitError:
            return None
        return cls(Path(top.strip()))

    def _git(
        self,
        *args: str,
        timeout: float | None = None,
        ok_codes: tuple[int, ...] = (0,),
        cancel: threading.Event | None = None,
        max_lines: int | None = None,
        errors: str = "replace",
    ) -> str:
        limit = GIT_TIMEOUT_SECONDS if timeout is None else timeout
        return run(
            self.root,
            args,
            timeout=limit,
            ok_codes=ok_codes,
            cancel=cancel,
            max_lines=max_lines,
            errors=errors,
        )

    def _has_unmerged_files(self) -> bool:
        try:
            return self._git("ls-files", "--unmerged", "-z") != ""
        except GitError:
            return False

    def _has_head(self) -> bool:
        return self._git("rev-parse", "--verify", "-q", "HEAD", ok_codes=(0, 1)) != ""

    def status(self) -> RepoStatus:
        status = parse_status(
            self._git(
                "status",
                "--porcelain=v2",
                "-z",
                "--branch",
                "--untracked-files=all",
                errors="surrogateescape",
            )
        )
        merging = self._git("rev-parse", "-q", "--verify", "MERGE_HEAD", ok_codes=(0, 1)) != ""
        return dataclasses.replace(status, merging=merging)

    def diff(self, change: Change) -> str:
        if change.kind == "?":
            # Exit code 1 means "there are differences", which is always true here.
            text = self._diff("--no-index", "--", os.devnull, change.path)
        elif self._has_head():
            # -M with both paths shows a rename as one, not as a new file.
            text = self._diff("-M", "HEAD", "--", *change.paths)
        else:
            text = self._diff("--cached", "--", change.path) + self._diff("--", change.path)
        lines = text.splitlines()
        if len(lines) > MAX_DIFF_LINES:
            # git was stopped there, so how many lines follow is not known.
            lines = [*lines[:MAX_DIFF_LINES], f"... cut at {MAX_DIFF_LINES} lines"]
        return "\n".join(lines)

    def _diff(self, *args: str) -> str:
        # Exit code 1 of --no-index means "there are differences". Reading
        # stops one line past the limit, so a huge file is never read whole.
        return self._git("diff", *args, ok_codes=(0, 1), max_lines=MAX_DIFF_LINES)

    def stage(self, paths: Sequence[str]) -> None:
        self._git("add", "-A", "--", *paths)

    def unstage(self, paths: Sequence[str]) -> None:
        if self._has_head():
            self._git("restore", "--staged", "--", *paths)
        else:
            self._git("rm", "--cached", "-r", "-q", "--", *paths)

    def commit(self, summary: str, cancel: threading.Event | None = None) -> None:
        self._git("commit", "-q", "-m", summary, timeout=COMMIT_TIMEOUT_SECONDS, cancel=cancel)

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

    def push(
        self,
        credentials: Credentials | None = None,
        set_upstream: bool = False,
        cancel: threading.Event | None = None,
    ) -> None:
        # --porcelain puts one line per branch on stdout, in a format meant
        # for scripts; that is how a refused branch is recognized.
        args = ["push", "--porcelain"]
        if set_upstream:
            args += ["--set-upstream", DEFAULT_REMOTE, "HEAD"]
        output = _network(self.root, args, credentials, cancel)
        rejected, needs_pull = parse_push_rejections(output.out.decode("utf-8", "replace"))
        if rejected:
            # Git's message, then its line for each refused branch, which
            # names the reason, e.g. "(pre-receive hook declined)". The rest
            # of stdout is porcelain bookkeeping ("To <url>", "Done").
            raise PushRejected(
                "\n".join([message(output, "push", stdout=False), *rejected]),
                needs_pull=needs_pull,
            )
        if output.code != 0:
            raise GitError(message(output, "push", stdout=False))

    def pull(
        self, credentials: Credentials | None = None, cancel: threading.Event | None = None
    ) -> None:
        output = _network(self.root, ["pull"], credentials, cancel)
        if output.code == 0:
            return
        if self._has_unmerged_files():
            raise MergeConflict(message(output, "pull"))
        raise GitError(message(output, "pull"))


def _network(
    cwd: Path,
    args: Sequence[str],
    credentials: Credentials | None,
    cancel: threading.Event | None,
) -> Output:
    """Run a push, pull or clone with ``credentials`` and return its output.
    Raises AuthenticationFailed when the server refused it for want of valid
    credentials; any other failure is left to the caller."""
    with credential_config(credentials) as (config, env, refused):
        output = execute(
            cwd, args, timeout=NETWORK_TIMEOUT_SECONDS, config=config, env=env, cancel=cancel
        )
        if output.code != 0 and refused():
            raise AuthenticationFailed(message(output, args[0]))
    return output


def clone(
    url: str,
    dest: Path,
    credentials: Credentials | None = None,
    cancel: threading.Event | None = None,
) -> GitRepo:
    """Clone ``url`` into ``dest``, which must not exist or be empty, and
    return the new working copy. The credentials are not stored in it.

    Raises AuthenticationFailed, GitTimeout or GitCancelled for those cases,
    else GitError. When ``dest`` did not exist, a clone that fails or is
    stopped removes it, so it can be retried: Git cleans up when it fails,
    but not when it is killed.
    """
    _refuse_option(url, "a repository URL")
    dest = dest.absolute()
    created = not dest.exists()
    try:
        output = _network(Path.cwd(), ["clone", "--", url, str(dest)], credentials, cancel)
        if output.code != 0:
            raise GitError(message(output, "clone"))
    except GitError:
        # Only a directory this clone made; one the user made is left alone.
        if created:
            _remove_tree(dest)
        raise
    return GitRepo(dest)


def _remove_tree(path: Path) -> None:
    """Delete ``path`` and everything under it, as far as possible.

    Git makes its object files read-only, and on Windows a read-only file
    cannot be deleted until that flag is cleared.
    """

    def clear_read_only_and_retry(function, failed, _error) -> None:
        with contextlib.suppress(OSError):
            os.chmod(failed, stat.S_IWRITE)
            function(failed)

    if sys.version_info >= (3, 12):
        shutil.rmtree(path, onexc=clear_read_only_and_retry)
    else:
        shutil.rmtree(path, onerror=clear_read_only_and_retry)
