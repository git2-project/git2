"""GitRepo's local operations, against real repositories in tmp_path."""

import subprocess
import sys

import pytest

from git2cli.gitops import GitRepo
from git2cli.gitops import repo as repo_module
from git2cli.ports import Change, GitError

from ..tui.gitrepo import git, make_repo
from .conftest import install_hook


def test_discover_finds_the_top_level_from_a_subdirectory(tmp_path):
    repo = make_repo(tmp_path)
    (repo / "sub").mkdir()
    found = GitRepo.discover(repo / "sub")
    assert found is not None
    assert found.name == "billing-service"
    assert found.root == repo.resolve()


def test_discover_outside_a_repository_is_none(tmp_path):
    assert GitRepo.discover(tmp_path) is None


def test_discover_of_a_missing_directory_is_none(tmp_path):
    assert GitRepo.discover(tmp_path / "gone") is None


def test_clean_repository_has_no_changes(tmp_path):
    status = GitRepo.discover(make_repo(tmp_path)).status()
    assert status.branch == "main"
    assert status.changes == ()
    assert (status.ahead, status.behind) == (0, 0)


def test_status_lists_modified_and_untracked_files_with_spaces(tmp_path):
    repo = make_repo(tmp_path)
    (repo / "app.py").write_text("total = 2\n")
    (repo / "new dir").mkdir()
    (repo / "new dir" / "tax rules.py").write_text("rate = 18\n")

    changes = GitRepo.discover(repo).status().changes

    assert changes == (
        Change(path="app.py", kind="M", staged=False, unstaged=True),
        Change(path="new dir/tax rules.py", kind="?", staged=False, unstaged=True),
    )


def test_status_reads_a_non_ascii_file_name(tmp_path):
    repo = make_repo(tmp_path)
    (repo / "fatura özeti.md").write_text("ç\n")
    (change,) = GitRepo.discover(repo).status().changes
    assert change.path == "fatura özeti.md"


def test_stage_then_unstage_a_file(tmp_path):
    repo = GitRepo.discover(make_repo(tmp_path))
    (repo.root / "app.py").write_text("total = 2\n")

    repo.stage(["app.py"])
    assert repo.status().changes == (Change("app.py", "M", staged=True, unstaged=False),)

    repo.unstage(["app.py"])
    assert repo.status().changes == (Change("app.py", "M", staged=False, unstaged=True),)


def test_a_path_that_looks_like_an_option_is_staged_as_a_path(tmp_path):
    repo = GitRepo.discover(make_repo(tmp_path))
    (repo.root / "-A").write_text("x\n")
    repo.stage(["-A"])
    assert repo.status().changes == (Change("-A", "A", staged=True, unstaged=False),)


def test_unstage_works_before_the_first_commit(tmp_path):
    root = tmp_path / "empty"
    root.mkdir()
    git(root, "init", "-q", "-b", "main")
    (root / "a.txt").write_text("a\n")
    repo = GitRepo.discover(root)

    repo.stage(["a.txt"])
    assert repo.status().changes == (Change("a.txt", "A", staged=True, unstaged=False),)
    repo.unstage(["a.txt"])
    assert repo.status().changes == (Change("a.txt", "?", staged=False, unstaged=True),)


def test_diff_of_a_modified_and_of_an_untracked_file(tmp_path):
    repo = GitRepo.discover(make_repo(tmp_path))
    (repo.root / "app.py").write_text("total = 2\n")
    (repo.root / "tax.py").write_text("rate = 18\n")

    modified = repo.diff(Change("app.py", "M", staged=False, unstaged=True))
    untracked = repo.diff(Change("tax.py", "?", staged=False, unstaged=True))

    assert "-total = 1" in modified and "+total = 2" in modified
    assert "+rate = 18" in untracked


def test_a_long_diff_is_cut(tmp_path, monkeypatch):
    repo = GitRepo.discover(make_repo(tmp_path))
    (repo.root / "app.py").write_text("".join(f"line {i}\n" for i in range(50)))
    monkeypatch.setattr(repo_module, "MAX_DIFF_LINES", 10)

    lines = repo.diff(Change("app.py", "M", staged=False, unstaged=True)).splitlines()

    assert len(lines) == 11
    assert lines[-1].endswith("more lines")


def test_commit_records_only_the_staged_file(tmp_path):
    repo = GitRepo.discover(make_repo(tmp_path))
    (repo.root / "app.py").write_text("total = 2\n")
    (repo.root / "README.md").write_text("# billing v2\n")
    repo.stage(["app.py"])

    repo.commit("fix: add tax")

    assert git(repo.root, "log", "-1", "--format=%s").strip() == "fix: add tax"
    assert git(repo.root, "show", "--name-only", "--format=", "HEAD").split() == ["app.py"]
    assert repo.status().changes == (Change("README.md", "M", staged=False, unstaged=True),)


def test_a_summary_that_looks_like_an_option_is_the_message(tmp_path):
    repo = GitRepo.discover(make_repo(tmp_path))
    (repo.root / "app.py").write_text("total = 2\n")
    repo.stage(["app.py"])
    repo.commit("--amend")
    assert git(repo.root, "log", "--format=%s").split("\n")[:2] == ["--amend", "first"]


def test_commit_with_nothing_staged_raises_git_error_with_git_text(tmp_path):
    repo = GitRepo.discover(make_repo(tmp_path))
    with pytest.raises(GitError) as err:
        repo.commit("nothing")
    assert "nothing" in str(err.value).lower()


def test_a_refusing_hook_reaches_the_error_unchanged(tmp_path):
    repo = GitRepo.discover(make_repo(tmp_path))
    install_hook(repo.root / ".git", "pre-commit", "echo 'lint failed: tax.py' >&2\nexit 1\n")
    (repo.root / "app.py").write_text("total = 2\n")
    repo.stage(["app.py"])

    with pytest.raises(GitError) as err:
        repo.commit("add tax")

    assert str(err.value) == "lint failed: tax.py"


def test_a_hook_slower_than_the_timeout_becomes_a_git_error(tmp_path, monkeypatch):
    repo = GitRepo.discover(make_repo(tmp_path))
    install_hook(repo.root / ".git", "pre-commit", "sleep 5\n")
    (repo.root / "app.py").write_text("total = 2\n")
    repo.stage(["app.py"])
    monkeypatch.setattr(repo_module, "COMMIT_TIMEOUT_SECONDS", 1)

    with pytest.raises(GitError, match="git commit took longer than 1 s"):
        repo.commit("slow hook")


def test_a_rename_keeps_its_old_path_and_diffs_as_a_rename(tmp_path):
    repo = GitRepo.discover(make_repo(tmp_path))
    git(repo.root, "mv", "app.py", "total.py")
    (change,) = repo.status().changes
    assert change == Change("total.py", "R", staged=True, unstaged=False, orig_path="app.py")
    diff = repo.diff(change)
    assert "rename from app.py" in diff and "rename to total.py" in diff


def test_unstaging_a_rename_unstages_both_of_its_paths(tmp_path):
    repo = GitRepo.discover(make_repo(tmp_path))
    git(repo.root, "mv", "app.py", "total.py")
    (change,) = repo.status().changes
    repo.unstage(change.paths)
    assert git(repo.root, "diff", "--cached", "--name-only") == ""


def test_git_never_reads_the_terminal_ui_stdin(tmp_path):
    # A hook that reads input would otherwise eat the user's keystrokes. The
    # commit runs in a child process whose stdin holds "keystrokes"; the hook
    # writes whatever it can read to a file, which must stay empty.
    repo = make_repo(tmp_path)
    # Hooks run in the top-level directory.
    install_hook(repo / ".git", "pre-commit", "cat > .git/hook-stdin\n")
    (repo / "app.py").write_text("total = 2\n")
    git(repo, "add", "app.py")
    script = (
        "import sys; from pathlib import Path; from git2cli.gitops import GitRepo; "
        "GitRepo(Path(sys.argv[1])).commit('x')"
    )

    subprocess.run(
        [sys.executable, "-c", script, str(repo)], input=b"keystrokes\n", check=True, timeout=60
    )

    assert (repo / ".git" / "hook-stdin").read_bytes() == b""
