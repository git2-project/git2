"""Pilot tests of the UX conventions (docs/design/tui-v0.md, section 4.1) on
the Changes screen: one top bar, a visible focused pane, the message line,
the help panel, vim keys and a friendly refusal before Git is called."""

from textual.widgets import Header, HelpPanel, OptionList, Static

from git2cli.tui.app import Git2App
from git2cli.tui.changes import diff_text

from .gitrepo import git
from .test_changes import SIZE, dirty_repo, settle


def message_of(app: Git2App) -> Static:
    return app.screen.query_one("#message", Static)


async def test_top_bar_names_repo_branch_and_change_count_once(tmp_path):
    app = Git2App(local_repo=dirty_repo(tmp_path))
    async with app.run_test(size=SIZE) as pilot:
        await settle(app, pilot)
        bar = str(app.screen.query_one("#top-bar", Static).content)
        assert "billing-service" in bar and "main" in bar and "±2" in bar
        # One title line: the screen has no second Header under the top bar.
        assert not app.screen.query(Header)


async def test_focused_pane_has_a_heavy_border_and_the_others_do_not(tmp_path):
    app = Git2App(local_repo=dirty_repo(tmp_path))
    async with app.run_test(size=SIZE) as pilot:
        await settle(app, pilot)
        changes = app.screen.query_one("#changes")
        diff_pane = app.screen.query_one("#diff-pane")
        assert changes.styles.border_top[0] == "heavy"
        assert diff_pane.styles.border_top[0] != "heavy"

        diff_pane.focus()
        await pilot.pause()
        assert diff_pane.styles.border_top[0] == "heavy"
        assert changes.styles.border_top[0] != "heavy"


async def test_message_line_describes_the_highlighted_file_when_idle(tmp_path):
    app = Git2App(local_repo=dirty_repo(tmp_path))
    async with app.run_test(size=SIZE) as pilot:
        await settle(app, pilot)
        assert str(message_of(app).content) == "app.py · modified · not staged"
        await pilot.press("down")
        await settle(app, pilot)
        assert str(message_of(app).content) == "tax.py · new file · not staged"


async def test_message_line_reports_what_space_and_commit_did(tmp_path):
    repo = dirty_repo(tmp_path)
    app = Git2App(local_repo=repo)
    async with app.run_test(size=SIZE) as pilot:
        await settle(app, pilot)
        await pilot.press("space")
        await settle(app, pilot)
        assert str(message_of(app).content) == "Staged app.py"
        assert message_of(app).has_class("success")

        await pilot.press("c", *"fix: total", "ctrl+s")
        await settle(app, pilot)
        assert str(message_of(app).content) == "Committed 1 file: fix: total"


async def test_commit_with_nothing_staged_is_refused_before_git_runs(tmp_path):
    repo = dirty_repo(tmp_path)
    app = Git2App(local_repo=repo)
    async with app.run_test(size=SIZE) as pilot:
        await settle(app, pilot)
        await pilot.press("c", *"nothing staged", "ctrl+s")
        await settle(app, pilot)
        text = str(message_of(app).content)
        assert text.startswith("Nothing staged.") and "space" in text
        assert message_of(app).has_class("error")
        assert git(repo.root, "log", "-1", "--format=%s").strip() == "first"


async def test_a_stages_all_then_unstages_all(tmp_path):
    repo = dirty_repo(tmp_path)
    app = Git2App(local_repo=repo)
    async with app.run_test(size=SIZE) as pilot:
        await settle(app, pilot)
        await pilot.press("a")
        await settle(app, pilot)
        assert str(message_of(app).content) == "Staged 2 files"

        await pilot.press("a")
        await settle(app, pilot)
        assert not any(change.staged for change in repo.status().changes)
        assert str(message_of(app).content) == "Unstaged 2 files"


async def test_j_and_k_move_in_the_change_list(tmp_path):
    app = Git2App(local_repo=dirty_repo(tmp_path))
    async with app.run_test(size=SIZE) as pilot:
        await settle(app, pilot)
        options = app.screen.query_one("#changes", OptionList)
        await pilot.press("j")
        assert options.highlighted == 1
        await pilot.press("k")
        assert options.highlighted == 0


async def test_question_mark_toggles_the_help_panel(tmp_path):
    app = Git2App(local_repo=dirty_repo(tmp_path))
    async with app.run_test(size=SIZE) as pilot:
        await settle(app, pilot)
        await pilot.press("question_mark")
        await pilot.pause()
        assert app.screen.query(HelpPanel)
        await pilot.press("question_mark")
        await pilot.pause()
        assert not app.screen.query(HelpPanel)


async def test_clean_tree_says_there_is_nothing_to_commit(tmp_path):
    from git2cli.tui.localgit import GitCliRepo

    from .gitrepo import make_repo

    app = Git2App(local_repo=GitCliRepo.discover(make_repo(tmp_path)))
    async with app.run_test(size=SIZE) as pilot:
        await settle(app, pilot)
        assert "clean" in str(app.screen.query_one("#diff", Static).content).lower()
        assert "clean" in str(message_of(app).content).lower()


def test_added_and_removed_diff_lines_get_a_tinted_background():
    text = diff_text("@@ -1 +1 @@\n-old\n+new\n same")
    styles = {
        text.plain[span.start : span.end].strip(): span.style
        for span in text.spans
        if text.plain[span.start : span.end].strip()
    }
    assert styles["+new"].bgcolor is not None
    assert styles["-old"].bgcolor is not None
    assert styles["@@ -1 +1 @@"].bgcolor is not None
