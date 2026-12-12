"""Credentials for push, pull and clone, against a Git server that asks for
HTTP Basic auth (git_http.py), as git2's gateway does."""

from pathlib import Path

import pytest
from git.cmd import Git

from git2cli.gitops import clone
from git2cli.ports import AuthenticationFailed, Credentials, GitError

from ..tui.gitrepo import git, make_repo
from .conftest import commit_file, make_remote
from .git_http import GitHTTPServer

# Quotes, $, a backslash and a space: none of them may change on the way to the server.
SECRET = "s3cret pa$$ 'q\" \\n"
ADA = Credentials("ada", SECRET)


@pytest.fixture
def server(tmp_path):
    make_remote(make_repo(tmp_path))  # tmp_path/billing-service.git
    with GitHTTPServer(tmp_path, "ada", SECRET) as running:
        yield running


def files_under(directory: Path) -> list[Path]:
    return [path for path in directory.rglob("*") if path.is_file()]


def test_clone_signs_in_and_keeps_the_secret_nowhere(tmp_path, server):
    repo = clone(server.url("billing-service.git"), tmp_path / "copy", ADA)

    assert (repo.root / "app.py").read_text() == "total = 1\n"
    assert server.authorizations[-1] == server.expected
    git_files = files_under(repo.root / ".git")
    assert not [path for path in git_files if SECRET.encode() in path.read_bytes()]
    assert "credential" not in (repo.root / ".git" / "config").read_text()


def test_push_and_pull_sign_in(tmp_path, server):
    url = server.url("billing-service.git")
    ada = clone(url, tmp_path / "ada", ADA)
    deniz = clone(url, tmp_path / "deniz", ADA)
    commit_file(ada.root, "tax.py", "rate = 18\n", "add tax")

    ada.push(ADA)
    deniz.pull(ADA)

    assert git(deniz.root, "log", "-1", "--format=%s").strip() == "add tax"


def test_without_credentials_git_asks_nobody_and_fails(
    tmp_path, server, monkeypatch, isolated_git_config
):
    # Every way Git could ask the user, pointing at a program that does not
    # exist: if Git tried one, its message would say it could not run it.
    monkeypatch.setenv("GIT_ASKPASS", "/nonexistent/askpass")
    monkeypatch.setenv("SSH_ASKPASS", "/nonexistent/ssh-askpass")
    isolated_git_config.write_text("[core]\n\taskPass = /nonexistent/core-askpass\n")

    with pytest.raises(AuthenticationFailed, match="terminal prompts disabled") as err:
        clone(server.url("billing-service.git"), tmp_path / "copy")

    assert "askpass" not in str(err.value)


def test_a_wrong_secret_gives_gits_message(tmp_path, server):
    with pytest.raises(AuthenticationFailed, match="Authentication failed"):
        clone(server.url("billing-service.git"), tmp_path / "copy", Credentials("ada", "wrong"))
    assert not (tmp_path / "copy").exists()


def test_a_failure_after_signing_in_is_not_an_authentication_failure(tmp_path, server):
    with pytest.raises(GitError) as err:
        clone(server.url("no-such-repo.git"), tmp_path / "copy", ADA)
    assert not isinstance(err.value, AuthenticationFailed)


def test_a_credential_helper_the_user_configured_is_neither_asked_nor_told(
    tmp_path, server, isolated_git_config
):
    # Helpers like the keychain or Git Credential Manager, one for every URL
    # and one for this server only: they would answer "get" in place of our
    # credentials and save them on "store".
    marker = tmp_path / "helper-called"
    helper = f"\"!f() {{ echo $1 >> '{marker.as_posix()}'; }}; f\""
    url = server.url("billing-service.git")
    base = url.removesuffix("/billing-service.git")
    isolated_git_config.write_text(
        f'[credential]\n\thelper = {helper}\n[credential "{base}"]\n\thelper = {helper}\n'
    )

    repo = clone(url, tmp_path / "copy", ADA)
    commit_file(repo.root, "tax.py", "rate = 18\n", "add tax")
    repo.push(ADA)
    with pytest.raises(GitError):
        clone(url, tmp_path / "anonymous")

    assert not marker.exists()


def test_the_secret_is_never_on_a_command_line(tmp_path, server, monkeypatch):
    commands: list[list[str]] = []
    real_execute = Git.execute

    def spy(self, command, *args, **kwargs):
        commands.append([str(part) for part in command])
        return real_execute(self, command, *args, **kwargs)

    monkeypatch.setattr(Git, "execute", spy)
    repo = clone(server.url("billing-service.git"), tmp_path / "copy", ADA)
    repo.pull(ADA)

    assert len(commands) == 2
    assert not [part for command in commands for part in command if SECRET in part]
    assert not [part for command in commands for part in command if "s3cret" in part]


def test_credentials_refuse_a_line_break():
    with pytest.raises(ValueError, match="line break"):
        Credentials("ada", "pass\nusername=mallory")
    with pytest.raises(ValueError, match="line break"):
        Credentials("ada\r", "pass")


def test_credentials_keep_the_secret_out_of_their_repr():
    assert "s3cret" not in repr(ADA)
    assert "ada" in repr(ADA)
