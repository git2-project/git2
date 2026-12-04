"""How gitops runs git: one process per call, started by GitPython.

GitPython finds the git executable (``GIT_PYTHON_GIT_EXECUTABLE`` overrides
it), starts it without a shell and with stdin closed, and sets ``LC_ALL=C``,
so Git's messages are in English. gitops then waits for the process itself:
GitPython's own time limit (``kill_after_timeout``) is not supported on
Windows, and its ``GitCommandError`` reformats Git's message, which must
reach the user unchanged (FR-35).
"""

import os
import subprocess
from collections.abc import Mapping, Sequence
from pathlib import Path

from git2cli.ports import Credentials, GitError

# GitPython looks for git when it is imported and raises ImportError if there
# is none. ``git2 --version`` and the terminal UI must still start without Git,
# so only a Git operation reports it, as GitNotFound. A value the user set wins.
os.environ.setdefault("GIT_PYTHON_REFRESH", "quiet")

from git.cmd import Git  # noqa: E402
from git.exc import GitCommandNotFound  # noqa: E402

# Git must never ask the user anything: the terminal UI owns the terminal, and
# a prompt there would hang the operation (design section 6). An empty
# GIT_ASKPASS also skips core.askPass and SSH_ASKPASS, which Git tries before
# the terminal, so no askpass program (a GUI dialog, an editor's helper) opens.
_NO_PROMPTS = {"GIT_TERMINAL_PROMPT": "0", "GIT_ASKPASS": ""}

# The credential helper of a network operation. Git runs it through ``sh``
# (Git for Windows ships one) with the action as $1, and only ``get`` is
# answered: ``store`` and ``erase`` are ignored, so nothing is saved. The
# values come from the environment of that one git process, so the command
# line and the config carry only the variable names. printf, not echo, so a
# backslash in the secret stays a backslash.
_USERNAME_VAR = "GIT2_CREDENTIAL_USERNAME"
_SECRET_VAR = "GIT2_CREDENTIAL_SECRET"
_HELPER = (
    '!f() { test "$1" = get || return 0; '
    f"printf 'username=%s\\n' \"${_USERNAME_VAR}\"; "
    f"printf 'password=%s\\n' \"${_SECRET_VAR}\"; }}; f"
)


class GitNotFound(GitError):
    """git cannot be started: it is not installed or not on PATH."""


def credential_config(
    credentials: Credentials | None,
) -> tuple[list[str], dict[str, str]]:
    """The ``-c`` settings and environment that give a network operation its
    credentials, and only those.

    The empty ``credential.helper`` comes first and drops every helper the
    user configured (a keychain, ``store``, Git Credential Manager), also those
    set for one URL, so none answers in place of ``credentials`` or saves
    them. Without credentials Git has nothing to ask, and a server that wants
    a password gets refused.
    """
    config = ["credential.helper="]
    if credentials is None:
        return config, {}
    config.append("credential.helper=" + _HELPER)
    return config, {_USERNAME_VAR: credentials.username, _SECRET_VAR: credentials.secret}


def run(
    cwd: Path,
    args: Sequence[str],
    *,
    timeout: float,
    config: Sequence[str] = (),
    env: Mapping[str, str] | None = None,
    ok_codes: tuple[int, ...] = (0,),
) -> str:
    """Run ``git -c <config>... <args>`` in ``cwd`` and return its stdout.

    Raises GitError with Git's message (stderr, else stdout) when the exit
    code is not in ``ok_codes``, or when git runs longer than ``timeout``
    seconds; then git is killed. A hook git started may outlive it.
    """
    # Checked here because GitPython reports a missing directory like a
    # missing git executable.
    if not cwd.is_dir():
        raise GitError(f"{cwd} is not a directory")
    command = [Git.GIT_PYTHON_GIT_EXECUTABLE]
    for setting in config:
        command += ["-c", setting]
    command += args
    try:
        process = Git(str(cwd)).execute(
            command, as_process=True, env={**_NO_PROMPTS, **(env or {})}
        )
    except GitCommandNotFound as error:
        raise GitNotFound("git could not be started: install Git and put it on PATH") from error
    proc = process.proc
    try:
        out, err = proc.communicate(timeout=timeout)
    except subprocess.TimeoutExpired as expired:
        proc.kill()
        proc.wait()
        raise GitError(f"git {args[0]} took longer than {timeout:g} s and was stopped") from expired
    if proc.returncode not in ok_codes:
        message = (err or out).decode("utf-8", errors="replace").strip()
        raise GitError(message or f"git {args[0]} failed")
    return out.decode("utf-8", errors="replace")
