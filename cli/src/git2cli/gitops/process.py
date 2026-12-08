"""How gitops runs git: one process per call, started by GitPython.

GitPython finds the git executable (``GIT_PYTHON_GIT_EXECUTABLE`` overrides
it), starts it without a shell and with stdin closed, and sets ``LC_ALL=C``,
so Git's messages are in English. gitops then reads the output and waits for
the process itself: GitPython's own time limit (``kill_after_timeout``) is not
supported on Windows, its ``GitCommandError`` reformats Git's message, which
must reach the user unchanged (FR-35), and a caller must be able to stop git
(a thread worker cannot be stopped from outside).
"""

import contextlib
import os
import signal
import subprocess
import tempfile
import threading
import time
from collections.abc import Callable, Iterator, Mapping, Sequence
from dataclasses import dataclass
from pathlib import Path
from typing import IO

from git2cli.ports import Credentials, GitCancelled, GitError, GitNotFound, GitTimeout

# GitPython looks for git when it is imported and raises ImportError if there
# is none. ``git2 --version`` and the terminal UI must still start without Git,
# so only a Git operation reports it, as GitNotFound. A value the user set wins.
os.environ.setdefault("GIT_PYTHON_REFRESH", "quiet")

from git.cmd import Git  # noqa: E402
from git.exc import GitCommandNotFound  # noqa: E402

__all__ = ["GitNotFound", "Output", "credential_config", "execute", "message", "run"]

# Git must never ask the user anything: the terminal UI owns the terminal, and
# a prompt there would hang the operation (design section 6). An empty
# GIT_ASKPASS also skips core.askPass and SSH_ASKPASS, which Git tries before
# the terminal, so no askpass program (a GUI dialog, an editor's helper) opens.
_NO_PROMPTS = {"GIT_TERMINAL_PROMPT": "0", "GIT_ASKPASS": ""}

# How often a running git is checked for a cancel or its time limit.
POLL_SECONDS = 0.1
# After git is killed, how long its output readers may take to finish: a hook
# git started can keep the pipes open after git is gone.
_DRAIN_SECONDS = 2.0

# The credential helper of a network operation. Git runs it through ``sh``
# (Git for Windows ships one) with the action as $1. Every action is appended
# to the file named by _LOG_VAR: Git sends ``erase`` when the server refused
# the credentials, and ``get`` when the server asked for some, which is how
# AuthenticationFailed is told apart without reading Git's message. Only
# ``get`` is answered, and only with credentials: ``store`` saves nothing.
# The values come from the environment of that one git process, so the
# command line and the config carry only the variable names. printf, not
# echo, so a backslash in the secret stays a backslash.
_USERNAME_VAR = "GIT2_CREDENTIAL_USERNAME"
_SECRET_VAR = "GIT2_CREDENTIAL_SECRET"
_LOG_VAR = "GIT2_CREDENTIAL_LOG"
_LOG_ACTION = f'printf \'%s\\n\' "$1" >> "${_LOG_VAR}"; '
_ANSWER = (
    'test "$1" = get || return 0; '
    f"printf 'username=%s\\n' \"${_USERNAME_VAR}\"; "
    f"printf 'password=%s\\n' \"${_SECRET_VAR}\"; "
)


@dataclass(frozen=True)
class Output:
    """What a finished git printed. ``cut`` is True when stdout reached the
    line limit and git was stopped there; ``code`` is then meaningless."""

    code: int
    out: bytes
    err: bytes
    cut: bool = False


@contextlib.contextmanager
def credential_config(
    credentials: Credentials | None,
) -> Iterator[tuple[list[str], dict[str, str], Callable[[], bool]]]:
    """The ``-c`` settings and environment that give a network operation its
    credentials, and only those, plus a check that says, once git is done,
    whether the server refused it for want of valid credentials.

    The empty ``credential.helper`` comes first and drops every helper the
    user configured (a keychain, ``store``, Git Credential Manager), also those
    set for one URL, so none answers in place of ``credentials`` or saves
    them. Without credentials our helper answers nothing, and a server that
    wants a password gets refused.
    """
    with tempfile.TemporaryDirectory(prefix="git2-credential-") as directory:
        log = Path(directory) / "actions"
        env = {_LOG_VAR: log.as_posix()}
        body = _LOG_ACTION
        if credentials is not None:
            body += _ANSWER
            env |= {_USERNAME_VAR: credentials.username, _SECRET_VAR: credentials.secret}
        config = ["credential.helper=", "credential.helper=!f() { " + body + "}; f"]

        def refused() -> bool:
            actions = log.read_text().split() if log.exists() else []
            return "erase" in actions or (credentials is None and "get" in actions)

        yield config, env, refused


class _Reader(threading.Thread):
    """Reads one pipe to its end, or stdout up to ``max_lines`` + 1 lines."""

    def __init__(self, pipe: IO[bytes], max_lines: int | None = None) -> None:
        super().__init__(daemon=True)
        self.pipe = pipe
        self.max_lines = max_lines
        self.chunks: list[bytes] = []
        self.cut = False
        self.start()

    def run(self) -> None:
        read = getattr(self.pipe, "read1", self.pipe.read)
        lines = 0
        while chunk := read(65536):
            self.chunks.append(chunk)
            if self.max_lines is not None:
                lines += chunk.count(b"\n")
                if lines > self.max_lines:
                    self.cut = True
                    return

    def data(self) -> bytes:
        data = b"".join(self.chunks)
        if self.cut and self.max_lines is not None:
            # One line more than the limit, so the caller can tell it was cut.
            data = b"\n".join(data.split(b"\n")[: self.max_lines + 1])
        return data


def execute(
    cwd: Path,
    args: Sequence[str],
    *,
    timeout: float,
    config: Sequence[str] = (),
    env: Mapping[str, str] | None = None,
    cancel: threading.Event | None = None,
    max_lines: int | None = None,
) -> Output:
    """Run ``git -c <config>... <args>`` in ``cwd`` and return what it printed,
    whatever its exit code.

    git is stopped, and GitTimeout or GitCancelled raised, when it runs longer
    than ``timeout`` seconds or when ``cancel`` is set; so is any exception
    while waiting (Ctrl+C in a ``git2`` command). With ``max_lines``, git is
    stopped once stdout passes that many lines. Stopping git also stops the
    programs it started (hooks, the HTTP transport).
    """
    # Checked here because GitPython reports a missing directory like a
    # missing git executable.
    if not cwd.is_dir():
        raise GitError(f"{cwd} is not a directory")
    if cancel is not None and cancel.is_set():
        raise GitCancelled(f"git {args[0]} was cancelled")
    command = [Git.GIT_PYTHON_GIT_EXECUTABLE]
    for setting in config:
        command += ["-c", setting]
    command += args
    # Its own session, so the programs git starts can be stopped with it.
    # (On Windows, _ProcessTree puts git in a job object instead.)
    session = {} if os.name == "nt" else {"start_new_session": True}
    try:
        process = Git(str(cwd)).execute(
            command, as_process=True, env={**_NO_PROMPTS, **(env or {})}, **session
        )
    except GitCommandNotFound as error:
        raise GitNotFound("git could not be started: install Git and put it on PATH") from error
    proc = process.proc
    # gitops stops git and closes its pipes itself, below. GitPython's own
    # cleanup would close a pipe a reader thread still blocks on, and on
    # Windows that close waits for the read to end.
    process.proc = None
    tree = _ProcessTree(proc)
    out, err = _Reader(proc.stdout, max_lines), _Reader(proc.stderr)
    deadline = time.monotonic() + timeout
    try:
        while True:
            try:
                code = proc.wait(timeout=POLL_SECONDS)
                break
            except subprocess.TimeoutExpired:
                pass
            if out.cut:
                tree.kill(out, err)
                return Output(0, out.data(), err.data(), cut=True)
            _check(cancel, deadline, args[0], timeout)
        # git has exited; its pipes close once every program it started has
        # too, which a hook that left something running may delay.
        while out.is_alive() or err.is_alive():
            out.join(POLL_SECONDS)
            err.join(POLL_SECONDS)
            _check(cancel, deadline, args[0], timeout)
    except BaseException:
        tree.kill(out, err)
        raise
    finally:
        tree.close()
        for reader in (out, err):
            if not reader.is_alive():
                reader.pipe.close()
    return Output(code, out.data(), err.data(), cut=out.cut)


def _check(cancel: threading.Event | None, deadline: float, name: str, timeout: float) -> None:
    if cancel is not None and cancel.is_set():
        raise GitCancelled(f"git {name} was cancelled")
    if time.monotonic() >= deadline:
        raise GitTimeout(f"git {name} took longer than {timeout:g} s and was stopped")


class _ProcessTree:
    """git and every program it starts (hooks, the HTTP transport), so that
    stopping git stops them too.

    On POSIX they share git's process group. On Windows that is not enough,
    and ``taskkill /T`` misses programs a hook's ``sh`` starts, so git is put
    in a job object, which every process it starts joins. A program git
    starts in the instant before that is not in the job.
    """

    def __init__(self, proc: subprocess.Popen) -> None:
        self.proc = proc
        self._job = _windows_job(proc) if os.name == "nt" else None

    def kill(self, *readers: _Reader) -> None:
        """Kill them all, then give the output readers a moment to finish."""
        if self._job is not None:
            _kernel32().TerminateJobObject(self._job, 1)
        elif os.name != "nt":
            with contextlib.suppress(ProcessLookupError, PermissionError):
                os.killpg(self.proc.pid, signal.SIGKILL)
        with contextlib.suppress(OSError):
            self.proc.kill()
        self.proc.wait()
        for reader in readers:
            reader.join(_DRAIN_SECONDS)

    def close(self) -> None:
        # Closing the job does not end its processes: a background program a
        # hook left running on purpose keeps running, as it would without gitops.
        if self._job is not None:
            _kernel32().CloseHandle(self._job)
            self._job = None


def _kernel32():  # pragma: no cover - Windows only
    import ctypes
    from ctypes import wintypes

    kernel32 = ctypes.WinDLL("kernel32", use_last_error=True)
    kernel32.CreateJobObjectW.argtypes = (ctypes.c_void_p, wintypes.LPCWSTR)
    kernel32.CreateJobObjectW.restype = wintypes.HANDLE
    kernel32.AssignProcessToJobObject.argtypes = (wintypes.HANDLE, wintypes.HANDLE)
    kernel32.AssignProcessToJobObject.restype = wintypes.BOOL
    kernel32.TerminateJobObject.argtypes = (wintypes.HANDLE, wintypes.UINT)
    kernel32.TerminateJobObject.restype = wintypes.BOOL
    kernel32.CloseHandle.argtypes = (wintypes.HANDLE,)
    kernel32.CloseHandle.restype = wintypes.BOOL
    return kernel32


def _windows_job(proc: subprocess.Popen) -> int | None:  # pragma: no cover - Windows only
    """A job object holding ``proc``, or None when Windows refuses one; then
    only git itself is killed."""
    kernel32 = _kernel32()
    job = kernel32.CreateJobObjectW(None, None)
    if not job:
        return None
    # Popen keeps the process handle in _handle on Windows.
    if not kernel32.AssignProcessToJobObject(job, int(proc._handle)):  # type: ignore[attr-defined]
        kernel32.CloseHandle(job)
        return None
    return job


def message(output: Output, command: str, *, stdout: bool = True) -> str:
    """Git's message for a failure, as Git printed it: stderr, then stdout.

    Both, because some commands split their report: a pull prints the fetch
    on stderr and the merge's CONFLICT lines on stdout.
    """
    streams = [output.err, output.out] if stdout else [output.err]
    parts = [stream.decode("utf-8", errors="replace").strip() for stream in streams]
    return "\n".join(part for part in parts if part) or f"git {command} failed"


def run(
    cwd: Path,
    args: Sequence[str],
    *,
    timeout: float,
    config: Sequence[str] = (),
    env: Mapping[str, str] | None = None,
    ok_codes: tuple[int, ...] = (0,),
    cancel: threading.Event | None = None,
    max_lines: int | None = None,
    errors: str = "replace",
) -> str:
    """``execute``, then stdout as text. Raises GitError with Git's message
    (stderr, else stdout) when the exit code is not in ``ok_codes``.

    ``errors`` is how bytes that are not UTF-8 are decoded: ``replace`` for
    text to show, ``surrogateescape`` for paths that go back to git, so a
    file name that is not UTF-8 still names the same file (as os.fsdecode).
    """
    output = execute(
        cwd,
        args,
        timeout=timeout,
        config=config,
        env=env,
        cancel=cancel,
        max_lines=max_lines,
    )
    if not output.cut and output.code not in ok_codes:
        raise GitError(message(output, args[0]))
    return output.out.decode("utf-8", errors=errors)
