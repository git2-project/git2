"""The parsers, on hand-written git output."""

import pytest

from git2cli.gitops.parse import parse_branches, parse_push_rejections, parse_status
from git2cli.ports import Branch, Change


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


def test_parse_branches_reads_current_upstream_and_every_track_form():
    raw = "\n".join(
        [
            "refs/heads/main\0*\0origin/main\0",
            "refs/heads/feat/invoice\0 \0origin/feat/invoice\0ahead 2, behind 1",
            "refs/heads/fix/a\0 \0origin/fix/a\0ahead 3",
            "refs/heads/fix/b\0 \0origin/fix/b\0behind 4",
            "refs/heads/old\0 \0origin/old\0gone",
            "refs/heads/local\0 \0\0",
            "",
        ]
    )
    assert parse_branches(raw) == (
        Branch("feat/invoice", current=False, upstream="origin/feat/invoice", ahead=2, behind=1),
        Branch("fix/a", current=False, upstream="origin/fix/a", ahead=3),
        Branch("fix/b", current=False, upstream="origin/fix/b", behind=4),
        Branch("local", current=False),
        Branch("main", current=True, upstream="origin/main"),
        Branch("old", current=False, upstream="origin/old"),
    )


def test_parse_branches_keeps_a_name_with_a_unicode_line_separator():
    assert parse_branches("refs/heads/a b\0 \0\0\n") == (Branch("a b", current=False),)


def test_parse_branches_of_no_branches():
    assert parse_branches("") == ()


def test_parse_status_marks_a_detached_head():
    status = parse_status("# branch.oid abc\0# branch.head (detached)\0")
    assert status.detached
    assert not parse_status("# branch.oid abc\0# branch.head main\0").detached


def test_push_rejections_are_the_lines_flagged_with_a_bang():
    raw = (
        "To ../billing.git\n"
        "=\trefs/heads/docs:refs/heads/docs\t[up to date]\n"
        "!\trefs/heads/main:refs/heads/main\t[remote rejected] (pre-receive hook declined)\n"
        "Done\n"
    )
    rejected, needs_pull = parse_push_rejections(raw)
    assert rejected == [
        "!\trefs/heads/main:refs/heads/main\t[remote rejected] (pre-receive hook declined)"
    ]
    assert not needs_pull


@pytest.mark.parametrize("reason", ["(fetch first)", "(non-fast-forward)"])
def test_a_branch_behind_the_remote_needs_a_pull(reason):
    raw = f"To ../billing.git\n!\tHEAD:refs/heads/main\t[rejected] {reason}\nDone\n"
    assert parse_push_rejections(raw) == ([f"!\tHEAD:refs/heads/main\t[rejected] {reason}"], True)


def test_a_pull_does_not_fix_a_push_when_one_branch_was_refused_by_the_remote():
    raw = (
        "!\trefs/heads/a:refs/heads/a\t[rejected] (fetch first)\n"
        "!\trefs/heads/b:refs/heads/b\t[remote rejected] (pre-receive hook declined)\n"
    )
    assert parse_push_rejections(raw)[1] is False


def test_a_successful_push_has_no_rejections():
    raw = "To ../billing.git\n \tHEAD:refs/heads/main\t1a2b..3c4d\nDone\n"
    assert parse_push_rejections(raw) == ([], False)
