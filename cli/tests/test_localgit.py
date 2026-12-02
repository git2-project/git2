import subprocess

import pytest

from git2cli import localgit
from git2cli.localgit import GitCliRepo, parse_status
from git2cli.ports import Change, GitError

from .tui.gitrepo import git, make_repo


def test_discover_finds_the_top_level_from_a_subdirectory(tmp_path):
    repo = make_repo(tmp_path)
    (repo / "sub").mkdir()
    found = GitCliRepo.discover(repo / "sub")
    assert found is not None
    assert found.name == "billing-service"


def test_discover_outside_a_repository_is_none(tmp_path):
    assert GitCliRepo.discover(tmp_path) is None


def test_clean_repository_has_no_changes(tmp_path):
    status = GitCliRepo.discover(make_repo(tmp_path)).status()
    assert status.branch == "main"
    assert status.changes == ()
    assert (status.ahead, status.behind) == (0, 0)


def test_status_lists_modified_and_untracked_files_with_spaces(tmp_path):
    repo = make_repo(tmp_path)
    (repo / "app.py").write_text("total = 2\n")
    (repo / "new dir").mkdir()
    (repo / "new dir" / "tax rules.py").write_text("rate = 18\n")

    changes = GitCliRepo.discover(repo).status().changes

    assert changes == (
        Change(path="app.py", kind="M", staged=False, unstaged=True),
        Change(path="new dir/tax rules.py", kind="?", staged=False, unstaged=True),
    )


def test_stage_then_unstage_a_file(tmp_path):
    repo = GitCliRepo.discover(make_repo(tmp_path))
    (repo.root / "app.py").write_text("total = 2\n")

    repo.stage(["app.py"])
    assert repo.status().changes == (Change("app.py", "M", staged=True, unstaged=False),)

    repo.unstage(["app.py"])
    assert repo.status().changes == (Change("app.py", "M", staged=False, unstaged=True),)


def test_unstage_works_before_the_first_commit(tmp_path):
    root = tmp_path / "empty"
    root.mkdir()
    git(root, "init", "-q", "-b", "main")
    (root / "a.txt").write_text("a\n")
    repo = GitCliRepo.discover(root)

    repo.stage(["a.txt"])
    assert repo.status().changes == (Change("a.txt", "A", staged=True, unstaged=False),)
    repo.unstage(["a.txt"])
    assert repo.status().changes == (Change("a.txt", "?", staged=False, unstaged=True),)


def test_diff_of_a_modified_and_of_an_untracked_file(tmp_path):
    repo = GitCliRepo.discover(make_repo(tmp_path))
    (repo.root / "app.py").write_text("total = 2\n")
    (repo.root / "tax.py").write_text("rate = 18\n")

    modified = repo.diff(Change("app.py", "M", staged=False, unstaged=True))
    untracked = repo.diff(Change("tax.py", "?", staged=False, unstaged=True))

    assert "-total = 1" in modified and "+total = 2" in modified
    assert "+rate = 18" in untracked


def test_commit_records_only_the_staged_file(tmp_path):
    repo = GitCliRepo.discover(make_repo(tmp_path))
    (repo.root / "app.py").write_text("total = 2\n")
    (repo.root / "README.md").write_text("# billing v2\n")
    repo.stage(["app.py"])

    repo.commit("fix: add tax")

    assert git(repo.root, "log", "-1", "--format=%s").strip() == "fix: add tax"
    assert git(repo.root, "show", "--name-only", "--format=", "HEAD").split() == ["app.py"]
    assert repo.status().changes == (Change("README.md", "M", staged=False, unstaged=True),)


def test_commit_with_nothing_staged_raises_git_error_with_git_text(tmp_path):
    repo = GitCliRepo.discover(make_repo(tmp_path))
    with pytest.raises(GitError) as err:
        repo.commit("nothing")
    assert "nothing" in str(err.value).lower()


def test_parse_status_reads_branch_ahead_behind_rename_and_conflict():
    raw = "\0".join(
        [
            "# branch.oid 1234",
            "# branch.head feat/invoice",
            "# branch.upstream origin/feat/invoice",
            "# branch.ab +2 -1",
            "1 .M N... 100644 100644 100644 aaa aaa src/total.go",
            "2 R. N... 100644 100644 100644 aaa aaa R100 new name.go",
            "old name.go",
            "u UU N... 100644 100644 100644 100644 aaa bbb ccc both.go",
            "? notes.txt",
            "! ignored.log",
            "",
        ]
    )
    status = parse_status(raw)
    assert (status.branch, status.ahead, status.behind) == ("feat/invoice", 2, 1)
    assert status.changes == (
        Change("src/total.go", "M", staged=False, unstaged=True),
        Change("new name.go", "R", staged=True, unstaged=False, orig_path="old name.go"),
        Change("both.go", "U", staged=False, unstaged=True),
        Change("notes.txt", "?", staged=False, unstaged=True),
    )


def test_parse_status_detached_head():
    status = parse_status("# branch.oid abc\0# branch.head (detached)\0")
    assert status.branch == "(detached)"


def test_a_hook_slower_than_the_timeout_becomes_a_git_error(tmp_path, monkeypatch):
    repo = GitCliRepo.discover(make_repo(tmp_path))
    hook = repo.root / ".git" / "hooks" / "pre-commit"
    hook.write_text("#!/bin/sh\nsleep 5\n")
    hook.chmod(0o755)
    (repo.root / "app.py").write_text("total = 2\n")
    repo.stage(["app.py"])
    monkeypatch.setattr(localgit, "COMMIT_TIMEOUT_SECONDS", 1)

    with pytest.raises(GitError, match="took longer than 1 s"):
        repo.commit("slow hook")


def test_a_rename_keeps_its_old_path_and_diffs_as_a_rename(tmp_path):
    repo = GitCliRepo.discover(make_repo(tmp_path))
    git(repo.root, "mv", "app.py", "total.py")
    (change,) = repo.status().changes
    assert change == Change("total.py", "R", staged=True, unstaged=False, orig_path="app.py")
    diff = repo.diff(change)
    assert "rename from app.py" in diff and "rename to total.py" in diff


def test_unstaging_a_rename_unstages_both_of_its_paths(tmp_path):
    repo = GitCliRepo.discover(make_repo(tmp_path))
    git(repo.root, "mv", "app.py", "total.py")
    (change,) = repo.status().changes
    repo.unstage(change.paths)
    assert git(repo.root, "diff", "--cached", "--name-only") == ""


def test_git_never_reads_the_terminal_ui_stdin(tmp_path, monkeypatch):
    # A hook that reads input would otherwise eat the user's keystrokes.
    repo = GitCliRepo.discover(make_repo(tmp_path))
    seen = []
    real_run = subprocess.run

    def spy(*args, **kwargs):
        seen.append(kwargs.get("stdin"))
        return real_run(*args, **kwargs)

    monkeypatch.setattr(localgit.subprocess, "run", spy)
    repo.status()
    assert seen and all(stdin is subprocess.DEVNULL for stdin in seen)
