"""Push, pull and clone against a bare repository on disk (no network)."""

import pytest

from git2cli.gitops import GitRepo, clone
from git2cli.gitops import repo as repo_module
from git2cli.ports import Branch, GitError, GitTimeout, PushRejected

from ..tui.gitrepo import git, make_repo
from .conftest import commit_file, install_hook, make_remote


def test_clone_returns_the_new_working_copy_on_the_default_branch(tmp_path):
    bare = make_remote(make_repo(tmp_path))

    repo = clone(str(bare), tmp_path / "copy")

    assert repo.root == (tmp_path / "copy").absolute()
    assert repo.name == "copy"
    assert repo.branches() == (Branch("main", current=True, upstream="origin/main"),)
    assert (repo.root / "app.py").read_text() == "total = 1\n"


def test_clone_into_a_directory_that_is_not_empty_gives_gits_message(tmp_path):
    bare = make_remote(make_repo(tmp_path))
    (tmp_path / "copy").mkdir()
    (tmp_path / "copy" / "notes.txt").write_text("mine\n")

    with pytest.raises(GitError, match="already exists and is not an empty directory"):
        clone(str(bare), tmp_path / "copy")


def test_clone_of_a_url_starting_with_a_dash_is_refused(tmp_path):
    with pytest.raises(GitError, match="cannot start with '-'"):
        clone("--upload-pack=touch pwned", tmp_path / "copy")
    assert not (tmp_path / "copy").exists()


def test_push_and_pull_carry_a_commit_between_two_clones(tmp_path):
    bare = make_remote(make_repo(tmp_path))
    ada = clone(str(bare), tmp_path / "ada")
    deniz = clone(str(bare), tmp_path / "deniz")
    commit_file(ada.root, "tax.py", "rate = 18\n", "add tax")

    ada.push()
    deniz.pull()

    assert git(deniz.root, "log", "-1", "--format=%s").strip() == "add tax"
    assert (deniz.root / "tax.py").read_text() == "rate = 18\n"


def test_pull_with_nothing_new_succeeds(tmp_path):
    bare = make_remote(make_repo(tmp_path))
    clone(str(bare), tmp_path / "copy").pull()


def test_push_of_a_branch_without_upstream_gives_gits_message(tmp_path):
    source = make_repo(tmp_path)
    make_remote(source)
    repo = GitRepo.discover(source)
    repo.create_branch("feat/invoice")

    with pytest.raises(GitError, match="no upstream branch"):
        repo.push()


def test_push_with_set_upstream_publishes_the_branch_and_follows_it(tmp_path):
    source = make_repo(tmp_path)
    bare = make_remote(source)
    repo = GitRepo.discover(source)
    repo.create_branch("feat/invoice")
    commit_file(source, "tax.py", "rate = 18\n", "add tax")

    repo.push(set_upstream=True)

    assert git(bare, "log", "-1", "--format=%s", "feat/invoice").strip() == "add tax"
    assert Branch("feat/invoice", current=True, upstream="origin/feat/invoice") in repo.branches()


def test_a_push_refused_by_a_pre_receive_hook_shows_the_hook_text(tmp_path):
    # FR-35: git-svc's protected-branch hook refuses with a reason, and the
    # user must see that reason exactly as the hook printed it.
    source = make_repo(tmp_path)
    bare = make_remote(source)
    install_hook(
        bare, "pre-receive", "echo 'main is protected: open a merge request' >&2\nexit 1\n"
    )
    before = git(bare, "rev-parse", "main")
    commit_file(source, "tax.py", "rate = 18\n", "add tax")

    with pytest.raises(PushRejected) as err:
        GitRepo.discover(source).push()

    assert not err.value.needs_pull
    # Git pads each "remote:" line with spaces, meant to clear a terminal line.
    lines = [line.rstrip() for line in str(err.value).splitlines()]
    assert "remote: main is protected: open a merge request" in lines
    assert "pre-receive hook declined" in str(err.value)
    assert git(bare, "rev-parse", "main") == before


def test_a_push_slower_than_the_network_timeout_becomes_a_git_error(tmp_path, monkeypatch):
    source = make_repo(tmp_path)
    make_remote(source)
    install_hook(source / ".git", "pre-push", "sleep 5\n")
    commit_file(source, "tax.py", "rate = 18\n", "add tax")
    monkeypatch.setattr(repo_module, "NETWORK_TIMEOUT_SECONDS", 1)

    with pytest.raises(GitTimeout, match="git push took longer than 1 s"):
        GitRepo.discover(source).push()
