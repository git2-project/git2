"""Pilot tests of the Changes screen against a real repository in tmp_path."""

import asyncio

from textual.widgets import Input, OptionList, Static

from git2cli.localgit import GitCliRepo
from git2cli.ports import Change, GitError
from git2cli.tui.app import Git2App
from git2cli.tui.changes import ChangesScreen

from .gitrepo import git, make_repo

SIZE = (120, 40)


async def settle(app: Git2App, pilot) -> None:
    """Wait until every Git worker finished and its result reached the UI.

    Polls instead of ``workers.wait_for_complete()``, which raises for a diff
    load that an exclusive worker cancelled on purpose. Bounded to 5 s.
    """
    for _ in range(500):
        await pilot.pause()
        if not any(worker.is_running for worker in app.workers):
            await pilot.pause()
            return
        await asyncio.sleep(0.01)
    raise AssertionError("Git workers still running after 5 s")


def changes_of(app: Git2App) -> list[str]:
    options = app.screen.query_one("#changes", OptionList)
    return [str(options.get_option_at_index(i).prompt) for i in range(options.option_count)]


def dirty_repo(tmp_path) -> GitCliRepo:
    repo = make_repo(tmp_path)
    (repo / "app.py").write_text("total = 2\n")
    (repo / "tax.py").write_text("rate = 18\n")
    return GitCliRepo.discover(repo)


async def test_opens_changes_with_top_bar_and_files(tmp_path):
    app = Git2App(local_repo=dirty_repo(tmp_path))
    async with app.run_test(size=SIZE) as pilot:
        await settle(app, pilot)
        assert isinstance(app.screen, ChangesScreen)
        bar = str(app.screen.query_one("#top-bar", Static).content)
        assert "billing-service" in bar and "main" in bar
        assert changes_of(app) == ["[ ] M app.py", "[ ] A tax.py"]


async def test_highlighted_file_shows_its_diff(tmp_path):
    app = Git2App(local_repo=dirty_repo(tmp_path))
    async with app.run_test(size=SIZE) as pilot:
        await settle(app, pilot)
        diff = str(app.screen.query_one("#diff", Static).content)
        assert "-total = 1" in diff and "+total = 2" in diff

        await pilot.press("down")
        await settle(app, pilot)
        assert "+rate = 18" in str(app.screen.query_one("#diff", Static).content)


async def test_space_stages_and_unstages_the_highlighted_file(tmp_path):
    repo = dirty_repo(tmp_path)
    app = Git2App(local_repo=repo)
    async with app.run_test(size=SIZE) as pilot:
        await settle(app, pilot)
        await pilot.press("space")
        await settle(app, pilot)
        assert changes_of(app)[0] == "[x] M app.py"
        assert Change("app.py", "M", staged=True, unstaged=False) in repo.status().changes

        await pilot.press("space")
        await settle(app, pilot)
        assert changes_of(app)[0] == "[ ] M app.py"


async def test_a_stages_everything(tmp_path):
    repo = dirty_repo(tmp_path)
    app = Git2App(local_repo=repo)
    async with app.run_test(size=SIZE) as pilot:
        await settle(app, pilot)
        await pilot.press("a")
        await settle(app, pilot)
        assert all(change.staged for change in repo.status().changes)
        assert changes_of(app) == ["[x] M app.py", "[x] A tax.py"]


async def test_letters_typed_in_the_summary_do_not_trigger_bindings(tmp_path):
    repo = dirty_repo(tmp_path)
    app = Git2App(local_repo=repo)
    async with app.run_test(size=SIZE) as pilot:
        await settle(app, pilot)
        await pilot.press("c")
        assert isinstance(app.focused, Input)

        await pilot.press("a", "space", "c")
        await settle(app, pilot)

        assert app.screen.query_one("#summary", Input).value == "a c"
        assert not any(change.staged for change in repo.status().changes)


async def test_commit_with_ctrl_s_commits_staged_files_and_clears_the_summary(tmp_path):
    repo = dirty_repo(tmp_path)
    app = Git2App(local_repo=repo)
    async with app.run_test(size=SIZE) as pilot:
        await settle(app, pilot)
        await pilot.press("space")  # stage app.py
        await settle(app, pilot)
        await pilot.press("c", *"fix: add tax", "ctrl+s")
        await settle(app, pilot)

        assert git(repo.root, "log", "-1", "--format=%s").strip() == "fix: add tax"
        assert app.screen.query_one("#summary", Input).value == ""
        assert changes_of(app) == ["[ ] A tax.py"]


async def test_commit_without_a_summary_is_refused(tmp_path):
    repo = dirty_repo(tmp_path)
    app = Git2App(local_repo=repo)
    async with app.run_test(size=SIZE) as pilot:
        await settle(app, pilot)
        await pilot.press("space", "c", "ctrl+s")
        await settle(app, pilot)
        assert git(repo.root, "log", "-1", "--format=%s").strip() == "first"
        assert "summary" in str(app.screen.query_one("#message", Static).content).lower()


async def test_git_error_is_shown_and_the_app_keeps_running(tmp_path):
    repo = dirty_repo(tmp_path)
    hook = repo.root / ".git" / "hooks" / "pre-commit"
    hook.write_text("#!/bin/sh\necho 'lint failed: tax.py' >&2\nexit 1\n")
    hook.chmod(0o755)
    app = Git2App(local_repo=repo)
    async with app.run_test(size=SIZE) as pilot:
        await settle(app, pilot)
        await pilot.press("space", "c", *"add tax", "ctrl+s")
        await settle(app, pilot)
        message = app.screen.query_one("#message", Static)
        assert "lint failed: tax.py" in str(message.content)
        assert message.has_class("error")
        assert app.is_running


async def test_file_names_are_not_read_as_markup(tmp_path):
    repo = make_repo(tmp_path)
    (repo / "[bold]x[").write_text("y\n")
    app = Git2App(local_repo=GitCliRepo.discover(repo))
    async with app.run_test(size=SIZE) as pilot:
        await settle(app, pilot)
        assert changes_of(app) == ["[ ] A [bold]x["]


async def test_r_reloads_changes_made_outside_the_app(tmp_path):
    repo = GitCliRepo.discover(make_repo(tmp_path))
    app = Git2App(local_repo=repo)
    async with app.run_test(size=SIZE) as pilot:
        await settle(app, pilot)
        assert changes_of(app) == []
        (repo.root / "README.md").write_text("changed\n")
        await pilot.press("R")
        await settle(app, pilot)
        assert changes_of(app) == ["[ ] M README.md"]


async def test_outside_a_repository_says_so(tmp_path):
    app = Git2App(local_repo=None)
    async with app.run_test(size=SIZE) as pilot:
        await pilot.pause()
        assert not isinstance(app.screen, ChangesScreen)
        assert (
            "not inside a git repository"
            in str(app.screen.query_one("#no-repo", Static).content).lower()
        )


async def test_diff_title_shows_a_markup_like_file_name_literally(tmp_path):
    repo = make_repo(tmp_path)
    (repo / "[red]x").write_text("y\n")
    app = Git2App(local_repo=GitCliRepo.discover(repo))
    async with app.run_test(size=SIZE) as pilot:
        await settle(app, pilot)
        # _border_title is what Textual renders; the public getter returns a str.
        assert app.screen.query_one("#diff-pane")._border_title.plain == "[red]x"


async def test_unstaging_a_rename_leaves_nothing_staged(tmp_path):
    repo = GitCliRepo.discover(make_repo(tmp_path))
    git(repo.root, "mv", "app.py", "total.py")
    app = Git2App(local_repo=repo)
    async with app.run_test(size=SIZE) as pilot:
        await settle(app, pilot)
        assert changes_of(app) == ["[x] R app.py → total.py"]
        await pilot.press("space")
        await settle(app, pilot)
        assert git(repo.root, "diff", "--cached", "--name-only") == ""
        assert str(app.screen.query_one("#message", Static).content) == (
            "Unstaged app.py → total.py"
        )


class FailingRepo:
    """A LocalRepo that is not GitCliRepo: the screen must still show its errors."""

    def __init__(self, inner: GitCliRepo) -> None:
        self.inner, self.root, self.name = inner, inner.root, inner.name

    def status(self):
        return self.inner.status()

    def diff(self, change):
        return self.inner.diff(change)

    def stage(self, paths):
        raise GitError("index.lock exists")

    unstage = stage
    commit = stage


async def test_any_local_repo_raising_the_port_error_is_shown(tmp_path):
    app = Git2App(local_repo=FailingRepo(dirty_repo(tmp_path)))
    async with app.run_test(size=SIZE) as pilot:
        await settle(app, pilot)
        await pilot.press("space")
        await settle(app, pilot)
        message = app.screen.query_one("#message", Static)
        assert str(message.content) == "index.lock exists"
        assert message.has_class("error")
