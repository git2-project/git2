"""Branches: list, create and switch, against real repositories."""

import pytest

from git2cli.gitops import GitRepo
from git2cli.ports import Branch, GitError

from ..tui.gitrepo import git, make_repo
from .conftest import commit_file, make_remote


def test_a_new_repository_has_its_one_branch_current(tmp_path):
    repo = GitRepo.discover(make_repo(tmp_path))
    assert repo.branches() == (Branch("main", current=True),)


def test_branches_count_commits_against_their_upstream(tmp_path):
    source = make_repo(tmp_path)
    bare = make_remote(source)
    other = tmp_path / "other"
    git(tmp_path, "clone", "-q", str(bare), str(other))
    commit_file(other, "remote.txt", "r\n", "on the remote")
    git(other, "push", "-q")
    commit_file(source, "local.txt", "l\n", "local 1")
    commit_file(source, "local2.txt", "l\n", "local 2")
    git(source, "fetch", "-q")

    assert GitRepo.discover(source).branches() == (
        Branch("main", current=True, upstream="origin/main", ahead=2, behind=1),
    )


def test_an_upstream_gone_from_the_remote_counts_nothing(tmp_path):
    source = make_repo(tmp_path)
    make_remote(source)
    git(source, "switch", "-q", "-c", "old")
    git(source, "push", "-q", "-u", "origin", "old")
    git(source, "push", "-q", "origin", "--delete", "old")

    branches = GitRepo.discover(source).branches()

    assert Branch("old", current=True, upstream="origin/old") in branches


def test_create_branch_switches_to_it(tmp_path):
    repo = GitRepo.discover(make_repo(tmp_path))
    repo.create_branch("feat/invoice")
    assert repo.status().branch == "feat/invoice"
    assert [branch.name for branch in repo.branches()] == ["feat/invoice", "main"]


def test_create_branch_keeps_local_changes(tmp_path):
    repo = GitRepo.discover(make_repo(tmp_path))
    (repo.root / "app.py").write_text("total = 2\n")
    repo.create_branch("feat/invoice")
    assert [change.path for change in repo.status().changes] == ["app.py"]


def test_create_branch_from_a_remote_branch_follows_it(tmp_path):
    source = make_repo(tmp_path)
    make_remote(source)
    commit_file(source, "local.txt", "l\n", "not pushed")
    repo = GitRepo.discover(source)

    repo.create_branch("hotfix", "origin/main")

    assert Branch("hotfix", current=True, upstream="origin/main") in repo.branches()
    assert git(source, "rev-parse", "HEAD") == git(source, "rev-parse", "origin/main")


def test_an_invalid_branch_name_gives_gits_message(tmp_path):
    repo = GitRepo.discover(make_repo(tmp_path))
    with pytest.raises(GitError, match="not a valid branch name"):
        repo.create_branch("a..b")


@pytest.mark.parametrize("name", ["-d", "--orphan=x"])
def test_a_branch_name_starting_with_a_dash_is_refused(tmp_path, name):
    repo = GitRepo.discover(make_repo(tmp_path))
    with pytest.raises(GitError, match="cannot start with '-'"):
        repo.create_branch(name)
    with pytest.raises(GitError, match="cannot start with '-'"):
        repo.create_branch("ok", start=name)
    with pytest.raises(GitError, match="cannot start with '-'"):
        repo.switch(name)
    assert repo.branches() == (Branch("main", current=True),)


def test_switch_to_another_branch(tmp_path):
    repo = GitRepo.discover(make_repo(tmp_path))
    git(repo.root, "branch", "fix/rounding")
    repo.switch("fix/rounding")
    assert repo.status().branch == "fix/rounding"


def test_switch_to_a_branch_only_on_the_remote_creates_one_that_follows_it(tmp_path):
    source = make_repo(tmp_path)
    make_remote(source)
    git(source, "push", "-q", "origin", "main:review")
    repo = GitRepo.discover(source)

    repo.switch("review")

    assert Branch("review", current=True, upstream="origin/review") in repo.branches()


def test_switch_that_would_overwrite_local_changes_is_refused_with_gits_message(tmp_path):
    source = make_repo(tmp_path)
    git(source, "switch", "-q", "-c", "other")
    commit_file(source, "app.py", "total = 3\n", "other total")
    git(source, "switch", "-q", "main")
    (source / "app.py").write_text("total = 2\n")
    repo = GitRepo.discover(source)

    with pytest.raises(GitError, match="would be overwritten"):
        repo.switch("other")

    assert repo.status().branch == "main"


def test_switch_to_a_missing_branch_gives_gits_message(tmp_path):
    repo = GitRepo.discover(make_repo(tmp_path))
    with pytest.raises(GitError, match="nowhere"):
        repo.switch("nowhere")
