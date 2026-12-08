"""The GitError subclasses a screen tells apart by type (design section 7),
and stopping git with a ``cancel`` event."""

import threading
import time
from pathlib import Path

import pytest

from git2cli.gitops import GitRepo, clone
from git2cli.ports import GitCancelled, GitError, MergeConflict, PushRejected

from ..tui.gitrepo import git, make_repo
from .conftest import commit_file, install_hook, make_remote


def two_clones(tmp_path: Path) -> tuple[GitRepo, GitRepo]:
    bare = make_remote(make_repo(tmp_path))
    return clone(str(bare), tmp_path / "ada"), clone(str(bare), tmp_path / "deniz")


def test_a_push_behind_the_remote_is_rejected_and_needs_a_pull(tmp_path):
    ada, deniz = two_clones(tmp_path)
    commit_file(ada.root, "tax.py", "rate = 18\n", "add tax")
    ada.push()
    commit_file(deniz.root, "fee.py", "fee = 2\n", "add fee")

    with pytest.raises(PushRejected) as err:
        deniz.push()

    assert err.value.needs_pull
    # Git's own message, then its line for the refused branch.
    assert "failed to push some refs" in str(err.value)
    assert "[rejected] (fetch first)" in str(err.value)


def test_a_pull_that_conflicts_raises_merge_conflict_and_leaves_a_merge(tmp_path):
    ada, deniz = two_clones(tmp_path)
    commit_file(ada.root, "app.py", "total = 2\n", "ada's total")
    ada.push()
    commit_file(deniz.root, "app.py", "total = 3\n", "deniz's total")
    # Without pull.rebase set, Git 2.27+ asks how to reconcile instead of merging.
    git(deniz.root, "config", "pull.rebase", "false")

    with pytest.raises(MergeConflict, match="CONFLICT"):
        deniz.pull()

    status = deniz.status()
    assert status.merging
    assert [change.kind for change in status.changes] == ["U"]


def test_a_pull_that_fails_without_a_conflict_is_a_plain_git_error(tmp_path):
    ada, deniz = two_clones(tmp_path)
    commit_file(ada.root, "app.py", "total = 2\n", "ada's total")
    ada.push()
    (deniz.root / "app.py").write_text("total = 3\n")  # not committed

    with pytest.raises(GitError) as err:
        deniz.pull()

    assert type(err.value) is GitError
    assert "would be overwritten" in str(err.value)


def cancel_after(seconds: float) -> threading.Event:
    cancel = threading.Event()
    threading.Timer(seconds, cancel.set).start()
    return cancel


def test_cancel_stops_a_push_and_the_hook_it_started(tmp_path):
    source = make_repo(tmp_path)
    make_remote(source)
    # The hook would leave a file behind if it were not stopped with git.
    install_hook(source / ".git", "pre-push", "sleep 2\ntouch hook-finished\n")
    commit_file(source, "tax.py", "rate = 18\n", "add tax")
    repo = GitRepo.discover(source)

    started = time.monotonic()
    with pytest.raises(GitCancelled, match="git push was cancelled"):
        repo.push(cancel=cancel_after(0.3))

    assert time.monotonic() - started < 2
    time.sleep(3)
    assert not (source / "hook-finished").exists()


def test_cancel_stops_a_commit_whose_hook_hangs(tmp_path):
    repo = GitRepo.discover(make_repo(tmp_path))
    install_hook(repo.root / ".git", "pre-commit", "sleep 30\n")
    (repo.root / "app.py").write_text("total = 2\n")
    repo.stage(["app.py"])

    started = time.monotonic()
    with pytest.raises(GitCancelled):
        repo.commit("slow hook", cancel=cancel_after(0.3))

    assert time.monotonic() - started < 10
    assert git(repo.root, "log", "-1", "--format=%s").strip() == "first"


def test_an_operation_already_cancelled_does_not_start_git(tmp_path):
    source = make_repo(tmp_path)
    make_remote(source)
    install_hook(source / ".git", "pre-push", "touch hook-ran\n")
    commit_file(source, "tax.py", "rate = 18\n", "add tax")
    cancel = threading.Event()
    cancel.set()

    with pytest.raises(GitCancelled):
        GitRepo.discover(source).push(cancel=cancel)

    assert not (source / "hook-ran").exists()


def test_a_cancelled_clone_leaves_no_directory_behind(tmp_path, isolated_git_config):
    bare = make_remote(make_repo(tmp_path))
    # A post-checkout hook from the clone's template holds the clone after it
    # has written its files.
    template = tmp_path / "template"
    (template / "hooks").mkdir(parents=True)
    install_hook(template, "post-checkout", "sleep 30\n")
    isolated_git_config.write_text(f"[init]\n\ttemplateDir = {template.as_posix()}\n")
    dest = tmp_path / "copy"
    cancel = threading.Event()

    def cancel_once_written() -> None:
        deadline = time.monotonic() + 20
        while not (dest / "app.py").exists() and time.monotonic() < deadline:
            time.sleep(0.05)
        cancel.set()

    threading.Thread(target=cancel_once_written, daemon=True).start()
    with pytest.raises(GitCancelled):
        clone(str(bare), dest, cancel=cancel)

    assert not dest.exists()


def test_a_failed_clone_leaves_a_directory_the_user_made(tmp_path):
    dest = tmp_path / "copy"
    dest.mkdir()

    with pytest.raises(GitError):
        clone(str(tmp_path / "missing.git"), dest)

    assert dest.is_dir()
