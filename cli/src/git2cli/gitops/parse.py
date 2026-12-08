"""Parsers for the git output gitops reads. GitPython has none for these
formats, so they live here and are tested without running git."""

from git2cli.ports import Branch, Change, RepoStatus

# for-each-ref fields, NUL-separated: a branch name cannot contain NUL or a
# line break, so one line is one branch and a field never holds a separator.
BRANCH_FORMAT = "%(refname)%00%(HEAD)%00%(upstream:short)%00%(upstream:track,nobracket)"


def _kind(xy: str) -> str:
    index, worktree = xy[0], xy[1]
    return index if index != "." else worktree


def parse_status(raw: str) -> RepoStatus:
    """Parse ``git status --porcelain=v2 -z --branch`` output.

    Porcelain v2 is the format Git documents for scripts
    (git-scm.com/docs/git-status, "Porcelain Format Version 2"). It is split on
    NUL and spaces, so paths with spaces or non-ASCII names are read as they
    are, with no quoting to undo.
    """
    branch, ahead, behind = "", 0, 0
    changes: list[Change] = []
    entries = iter(raw.split("\0"))
    for entry in entries:
        if entry.startswith("# branch.head "):
            branch = entry.removeprefix("# branch.head ")
        elif entry.startswith("# branch.ab "):
            plus, minus = entry.removeprefix("# branch.ab ").split(" ")
            ahead, behind = int(plus.removeprefix("+")), int(minus.removeprefix("-"))
        elif entry.startswith("1 "):
            fields = entry.split(" ", 8)
            xy = fields[1]
            changes.append(Change(fields[8], _kind(xy), xy[0] != ".", xy[1] != "."))
        elif entry.startswith("2 "):
            fields = entry.split(" ", 9)
            xy = fields[1]
            orig_path = next(entries)  # -z puts the old path in its own entry
            changes.append(Change(fields[9], _kind(xy), xy[0] != ".", xy[1] != ".", orig_path))
        elif entry.startswith("u "):
            changes.append(Change(entry.split(" ", 10)[10], "U", False, True))
        elif entry.startswith("? "):
            changes.append(Change(entry.removeprefix("? "), "?", False, True))
    detached = branch == "(detached)"
    return RepoStatus(branch, ahead, behind, tuple(changes), detached=detached)


def _track(track: str) -> tuple[int, int]:
    """``ahead 2, behind 1``, ``ahead 2``, ``behind 1``, ``gone`` or empty."""
    ahead = behind = 0
    for part in track.split(", "):
        word, _, count = part.partition(" ")
        if word == "ahead":
            ahead = int(count)
        elif word == "behind":
            behind = int(count)
    return ahead, behind


def parse_branches(raw: str) -> tuple[Branch, ...]:
    """Parse ``git for-each-ref --format=<BRANCH_FORMAT> refs/heads/`` output."""
    branches = []
    # split("\n"), not splitlines(): a branch name may hold U+2028 or U+0085,
    # which splitlines() would treat as line ends.
    for line in raw.split("\n"):
        if not line:
            continue
        refname, head, upstream, track = line.split("\0")
        ahead, behind = _track(track)
        branches.append(
            Branch(
                name=refname.removeprefix("refs/heads/"),
                current=head == "*",
                upstream=upstream or None,
                ahead=ahead,
                behind=behind,
            )
        )
    return tuple(sorted(branches, key=lambda branch: branch.name))


# The reasons ``git push --porcelain`` gives for a branch it did not send
# because the remote has commits the local branch lacks (git-scm.com/docs/git-push,
# "Output"): pulling first fixes those.
_PULL_FIRST = {"(fetch first)", "(non-fast-forward)"}


def parse_push_rejections(raw: str) -> tuple[list[str], bool]:
    """Read ``git push --porcelain`` stdout: the lines of refused branches,
    and whether every one of them would be fixed by a pull.

    Each ref line is ``<flag> TAB <from>:<to> TAB <summary> (<reason>)``, and
    the flag ``!`` means refused, by Git (``[rejected]``) or by the remote
    (``[remote rejected]``, a hook). The format is for scripts, not people,
    so it is read here instead of Git's messages.
    """
    rejected = [line for line in raw.split("\n") if line.startswith("!\t")]
    needs_pull = bool(rejected)
    for line in rejected:
        fields = line.split("\t")
        summary = fields[2] if len(fields) > 2 else ""
        kind, _, reason = summary.partition(" ")
        if kind != "[rejected]" or reason not in _PULL_FIRST:
            needs_pull = False
    return rejected, needs_pull
