"""The Changes screen: changed files, their diff, stage, unstage and commit.

Layout and keys follow docs/design/tui-v0.md, sections 4 and 5 (FR-84, FR-86).
Every Git call runs in a thread worker (Textual guide "Workers"), so a slow
repository never blocks the screen. Results reach the widgets through
``call_from_thread``, since Textual widgets are not thread-safe.
"""

import threading
from collections.abc import Callable

from rich.text import Text
from textual import work
from textual.app import ComposeResult
from textual.binding import Binding
from textual.containers import Horizontal, Vertical, VerticalScroll
from textual.content import Content
from textual.screen import Screen
from textual.widgets import Button, Footer, Header, Input, OptionList, Static
from textual.widgets.option_list import Option
from textual.worker import get_current_worker

from git2cli.tui.localgit import GitError
from git2cli.tui.ports import Change, LocalRepo, RepoStatus


def change_label(change: Change) -> Text:
    """``[x] M path``: [x] staged, [~] partly staged, [ ] not staged.

    A Text, never a markup string, so a file named ``[bold]`` stays literal.
    """
    box = "[x]" if not change.unstaged else "[~]" if change.staged else "[ ]"
    kind = "A" if change.kind == "?" else change.kind
    return Text(f"{box} {kind} {change.path}")


def diff_text(diff: str) -> Text:
    """Colors a unified diff by the first character of each line."""
    text = Text()
    for line in diff.splitlines():
        if line.startswith(("+++", "---", "diff ", "index ", "new file", "deleted file")):
            style = "dim"
        elif line.startswith("@@"):
            style = "cyan"
        elif line.startswith("+"):
            style = "green"
        elif line.startswith("-"):
            style = "red"
        else:
            style = ""
        text.append(line + "\n", style=style)
    return text


class ChangesScreen(Screen[None]):
    DEFAULT_CSS = """
    #repo-bar { height: 1; padding: 0 1; background: $panel; }
    #left { width: 40%; min-width: 30; }
    #changes { height: 1fr; border: round $primary; }
    #commit-box { height: auto; border: round $primary; padding: 0 1; }
    #commit { width: 100%; margin-top: 1; }
    #diff-pane { border: round $primary; }
    #message { height: auto; padding: 0 1; display: none; }
    #message.error { display: block; background: $error-darken-2; }
    """

    # Single letters do not fire while the summary Input has focus: Textual's
    # Input claims every printable key (Input.check_consume_key), even before
    # a priority binding. Pinned by test_letters_typed_in_the_summary_...
    BINDINGS = [
        Binding("space", "toggle_stage", "Stage"),
        Binding("a", "stage_all", "All"),
        Binding("c", "focus_summary", "Commit"),
        Binding("ctrl+s", "commit", "Commit", show=False),
        Binding("R", "refresh", "Refresh"),
        Binding("escape", "focus_changes", "Back", show=False),
    ]

    def __init__(self, repo: LocalRepo) -> None:
        super().__init__()
        self.repo = repo
        self.changes: tuple[Change, ...] = ()
        # Git takes index.lock per command; two quick key presses must not run
        # two Git commands at once, so every mutation and reload is serialized.
        self._git_lock = threading.Lock()

    def compose(self) -> ComposeResult:
        yield Header()
        yield Static(id="repo-bar")
        with Horizontal():
            with Vertical(id="left"):
                yield OptionList(id="changes")
                with Vertical(id="commit-box"):
                    yield Input(placeholder="Summary (required)", id="summary")
                    yield Button("Commit 0 files", id="commit", variant="primary")
            with VerticalScroll(id="diff-pane"):
                yield Static(id="diff")
        yield Static(id="message")
        yield Footer()

    def on_mount(self) -> None:
        self.query_one("#commit-box").border_title = "Commit"
        self.query_one("#changes", OptionList).focus()
        self.run_git(None)

    # Git work, off the UI thread.

    @work(thread=True, group="git")
    def run_git(self, operation: Callable[[], None] | None) -> None:
        """Runs ``operation`` (if any), then reloads the status."""
        with self._git_lock:
            try:
                if operation is not None:
                    operation()
                status = self.repo.status()
            except GitError as error:
                self.app.call_from_thread(self.show_error, str(error))
                return
        self.app.call_from_thread(self.show_status, status)

    @work(thread=True, exclusive=True, group="diff")
    def load_diff(self, change: Change) -> None:
        # exclusive: moving on cancels the previous load, so a slow diff can
        # never overwrite the one for the file now highlighted.
        try:
            diff = self.repo.diff(change)
        except GitError as error:
            diff = str(error)
        if not get_current_worker().is_cancelled:
            self.app.call_from_thread(self.query_one("#diff", Static).update, diff_text(diff))

    # UI updates, on the UI thread.

    def show_status(self, status: RepoStatus) -> None:
        self.query_one("#repo-bar", Static).update(
            Text.assemble(
                (self.repo.name, "bold"),
                "  │  branch ",
                (status.branch, "cyan"),
                f"  │  ↑{status.ahead} ↓{status.behind}",
            )
        )
        options = self.query_one("#changes", OptionList)
        previous = options.highlighted or 0
        self.changes = status.changes
        options.set_options([Option(change_label(change)) for change in self.changes])
        options.border_title = f"Changes ({len(self.changes)})"
        staged = sum(1 for change in self.changes if change.staged)
        self.query_one("#commit", Button).label = f"Commit {staged} file{'s' * (staged != 1)}"
        if self.changes:
            options.highlighted = min(previous, len(self.changes) - 1)
            self.show_diff_of(self.changes[options.highlighted])
        else:
            self.query_one("#diff-pane").border_title = ""
            self.query_one("#diff", Static).update(Text("No changes."))

    def show_error(self, message: str) -> None:
        widget = self.query_one("#message", Static)
        widget.update(Text(message))
        widget.set_class(bool(message), "error")

    def on_option_list_option_highlighted(self, event: OptionList.OptionHighlighted) -> None:
        if event.option_index < len(self.changes):
            self.show_diff_of(self.changes[event.option_index])

    def show_diff_of(self, change: Change) -> None:
        # Content, not a str: a str border title is read as markup.
        self.query_one("#diff-pane").border_title = Content(change.path)
        self.load_diff(change)

    def on_input_submitted(self, event: Input.Submitted) -> None:
        self.action_commit()

    def on_button_pressed(self, event: Button.Pressed) -> None:
        self.action_commit()

    # Actions bound to keys.

    def _highlighted(self) -> Change | None:
        index = self.query_one("#changes", OptionList).highlighted
        return self.changes[index] if index is not None and index < len(self.changes) else None

    def action_toggle_stage(self) -> None:
        change = self._highlighted()
        if change is None:
            return
        self.show_error("")
        if change.unstaged:
            self.run_git(lambda: self.repo.stage([change.path]))
        else:
            self.run_git(lambda: self.repo.unstage([change.path]))

    def action_stage_all(self) -> None:
        paths = [change.path for change in self.changes if change.unstaged]
        if paths:
            self.show_error("")
            self.run_git(lambda: self.repo.stage(paths))

    def action_focus_summary(self) -> None:
        self.query_one("#summary", Input).focus()

    def action_focus_changes(self) -> None:
        self.query_one("#changes", OptionList).focus()

    def action_refresh(self) -> None:
        self.show_error("")
        self.run_git(None)

    def action_commit(self) -> None:
        summary_input = self.query_one("#summary", Input)
        summary = summary_input.value.strip()
        if not summary:
            self.show_error("Write a summary first (c).")
            return
        self.show_error("")

        def commit() -> None:
            self.repo.commit(summary)
            self.app.call_from_thread(summary_input.clear)
            self.app.call_from_thread(self.action_focus_changes)

        self.run_git(commit)
