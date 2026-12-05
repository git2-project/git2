"""The Changes screen: changed files, their diff, stage, unstage and commit.

Layout and keys follow docs/design/tui-v0.md, sections 4 and 5 (FR-84, FR-86),
and the UX conventions of section 4.1: one top bar, a visible focused pane,
a message line, ``?`` for help. Every Git call runs in a thread worker
(Textual guide "Workers"), so a slow repository never blocks the screen.
Results reach the widgets through ``call_from_thread``, since Textual widgets
are not thread-safe.
"""

import threading
from collections.abc import Callable

from rich.style import Style
from rich.text import Text
from textual import work
from textual.app import ComposeResult
from textual.binding import Binding
from textual.containers import Horizontal, Vertical, VerticalScroll
from textual.content import Content
from textual.screen import Screen
from textual.widgets import Button, Footer, HelpPanel, Input, OptionList, Static
from textual.widgets.option_list import Option
from textual.worker import get_current_worker

from git2cli.ports import Change, GitError, LocalRepo, RepoStatus

# How long a result ("Staged app.py") stays on the message line before it
# goes back to describing the highlighted file. Errors stay until the next key.
MESSAGE_SECONDS = 4.0

CLEAN_TREE = "Working tree clean, nothing to commit."

KIND_WORDS = {
    "M": "modified",
    "A": "new file",
    "?": "new file",
    "D": "deleted",
    "R": "renamed",
    "C": "copied",
    "T": "type changed",
    "U": "conflict",
}
KIND_COLORS = {"M": "yellow", "A": "green", "?": "green", "D": "red", "U": "bold red"}

# Tinted backgrounds instead of colored text only: a long diff reads by its
# blocks, the way Fork and Osman's Go TUI show it.
ADDED = Style(color="green", bgcolor="#12301f")
REMOVED = Style(color="red", bgcolor="#3a1518")
HUNK = Style(color="cyan", bgcolor="#14283a")
FILE_HEADER = Style(dim=True)
FILE_HEADER_PREFIXES = (
    "+++",
    "---",
    "diff ",
    "index ",
    "new file",
    "deleted file",
    "rename ",
    "similarity ",
)


def _plural(count: int, word: str) -> str:
    return f"{count} {word}{'s' * (count != 1)}"


def stage_state(change: Change) -> str:
    if not change.unstaged:
        return "staged"
    return "partly staged" if change.staged else "not staged"


def shown_path(change: Change) -> str:
    """``old → new`` for a rename or copy, else the path."""
    return f"{change.orig_path} → {change.path}" if change.orig_path else change.path


def describe(change: Change) -> str:
    """The idle message line: ``app.py · modified · not staged``."""
    kind = KIND_WORDS.get(change.kind, change.kind)
    return f"{shown_path(change)} · {kind} · {stage_state(change)}"


def change_label(change: Change) -> Text:
    """``[x] M path``: [x] staged, [~] partly staged, [ ] not staged.

    A Text, never a markup string, so a file named ``[bold]`` stays literal.
    """
    box = "[x]" if not change.unstaged else "[~]" if change.staged else "[ ]"
    kind = "A" if change.kind == "?" else change.kind
    return Text.assemble(
        (box, "green" if box == "[x]" else "yellow" if box == "[~]" else "dim"),
        " ",
        (kind, KIND_COLORS.get(change.kind, "")),
        " ",
        shown_path(change),
    )


def diff_text(diff: str) -> Text:
    """Colors a unified diff by the first character of each line."""
    text = Text()
    for line in diff.splitlines():
        if line.startswith(FILE_HEADER_PREFIXES):
            style = FILE_HEADER
        elif line.startswith("@@"):
            style = HUNK
        elif line.startswith("+"):
            style = ADDED
        elif line.startswith("-"):
            style = REMOVED
        else:
            style = Style()
        text.append(line + "\n", style=style)
    return text


class ChangesScreen(Screen[None]):
    DEFAULT_CSS = """
    #top-bar { height: 1; padding: 0 1; background: $panel; }
    #left { width: 40%; min-width: 30; }
    #changes, #diff-pane, #commit-box {
        border: round $primary 40%;
        border-title-color: $text-muted;
    }
    #changes { height: 1fr; }
    #commit-box { height: auto; padding: 0 1; }
    #commit { width: 100%; margin-top: 1; }
    /* The focused pane is the one the keys act on: heavy, bright border. */
    #changes:focus, #diff-pane:focus, #commit-box:focus-within {
        border: heavy $accent;
        border-title-color: $accent;
        border-title-style: bold;
    }
    #message { height: auto; max-height: 5; padding: 0 1; color: $text-muted; }
    #message.success { color: $success; }
    #message.error { color: $text; background: $error 35%; }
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
        Binding("j", "cursor('down')", "Down", show=False),
        Binding("k", "cursor('up')", "Up", show=False),
        Binding("question_mark", "toggle_help", "Help"),
        Binding("escape", "focus_changes", "Back", show=False),
    ]

    def __init__(self, repo: LocalRepo) -> None:
        super().__init__()
        self.repo = repo
        self.changes: tuple[Change, ...] = ()
        # Git takes index.lock per command; two quick key presses must not run
        # two Git commands at once, so every mutation and reload is serialized.
        self._git_lock = threading.Lock()
        # True while a result or an error is on the message line, so the idle
        # description of the highlighted file does not overwrite it.
        self._message_held = False
        self._message_timer = None

    def compose(self) -> ComposeResult:
        yield Static(id="top-bar")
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
    def run_git(self, operation: Callable[[], str] | None) -> None:
        """Runs ``operation`` (if any), then reloads the status.

        ``operation`` returns the sentence for the message line on success.
        """
        done = ""
        with self._git_lock:
            try:
                if operation is not None:
                    done = operation()
                status = self.repo.status()
            except GitError as error:
                self.app.call_from_thread(self.say, str(error), "error")
                return
        self.app.call_from_thread(self.show_status, status)
        if done:
            self.app.call_from_thread(self.say, done, "success")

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

    # The message line.

    def say(self, message: str, kind: str = "info") -> None:
        """Shows a result (``success``) or an error until the next action.

        A success fades back to the idle description after MESSAGE_SECONDS;
        an error stays, since it is the one thing the user must read.
        """
        if self._message_timer is not None:
            self._message_timer.stop()
            self._message_timer = None
        widget = self.query_one("#message", Static)
        widget.set_class(kind == "success", "success")
        widget.set_class(kind == "error", "error")
        self._message_held = kind in ("success", "error")
        widget.update(Text(message))
        if kind == "success":
            self._message_timer = self.set_timer(MESSAGE_SECONDS, self.release_message)

    def release_message(self) -> None:
        self._message_timer = None
        self.say("")
        self.show_idle()

    def show_idle(self) -> None:
        if self._message_held:
            return
        change = self._highlighted()
        idle = describe(change) if change is not None else CLEAN_TREE
        self.query_one("#message", Static).update(Text(idle))

    # UI updates, on the UI thread.

    def show_status(self, status: RepoStatus) -> None:
        self.query_one("#top-bar", Static).update(
            Text.assemble(
                ("git2", "bold"),
                "  ",
                (self.repo.name, "bold"),
                "   ",
                (f" ⎇ {status.branch} ", "black on cyan"),
                "   ",
                (f"±{len(status.changes)}", "yellow" if status.changes else "dim"),
                f"   ↑{status.ahead} ↓{status.behind}",
            )
        )
        options = self.query_one("#changes", OptionList)
        previous = options.highlighted or 0
        self.changes = status.changes
        options.set_options([Option(change_label(change)) for change in self.changes])
        options.border_title = f"Changes ({len(self.changes)})"
        self.query_one("#commit", Button).label = f"Commit {_plural(self._staged_count(), 'file')}"
        if self.changes:
            options.highlighted = min(previous, len(self.changes) - 1)
            self.show_diff_of(self.changes[options.highlighted])
        else:
            self.query_one("#diff-pane").border_title = ""
            self.query_one("#diff", Static).update(Text(CLEAN_TREE))
        self.show_idle()

    def on_option_list_option_highlighted(self, event: OptionList.OptionHighlighted) -> None:
        if event.option_index < len(self.changes):
            self.show_diff_of(self.changes[event.option_index])
            self.show_idle()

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

    def _staged_count(self) -> int:
        return sum(1 for change in self.changes if change.staged)

    def _clear_message(self) -> None:
        self._message_held = False
        self.say("")
        self.show_idle()

    def action_toggle_stage(self) -> None:
        change = self._highlighted()
        if change is None:
            return
        self._clear_message()
        if change.unstaged:

            def stage() -> str:
                self.repo.stage([change.path])
                return f"Staged {shown_path(change)}"

            self.run_git(stage)
        else:

            def unstage() -> str:
                self.repo.unstage(change.paths)
                return f"Unstaged {shown_path(change)}"

            self.run_git(unstage)

    def action_stage_all(self) -> None:
        """Stages every unstaged file; when all are staged, unstages them all."""
        unstaged = [change.path for change in self.changes if change.unstaged]
        if unstaged:

            def stage_all() -> str:
                self.repo.stage(unstaged)
                return f"Staged {_plural(len(unstaged), 'file')}"

            operation = stage_all
        elif self.changes:
            staged = [path for change in self.changes for path in change.paths]

            def unstage_all() -> str:
                self.repo.unstage(staged)
                return f"Unstaged {_plural(len(self.changes), 'file')}"

            operation = unstage_all
        else:
            return
        self._clear_message()
        self.run_git(operation)

    def action_cursor(self, direction: str) -> None:
        options = self.query_one("#changes", OptionList)
        if direction == "down":
            options.action_cursor_down()
        else:
            options.action_cursor_up()

    def action_toggle_help(self) -> None:
        # Textual's own HelpPanel: the focused widget's help and every active key.
        if self.query(HelpPanel):
            self.app.action_hide_help_panel()
        else:
            self.app.action_show_help_panel()

    def action_focus_summary(self) -> None:
        self.query_one("#summary", Input).focus()

    def action_focus_changes(self) -> None:
        self.query_one("#changes", OptionList).focus()

    def action_refresh(self) -> None:
        self._clear_message()
        self.run_git(None)

    def action_commit(self) -> None:
        staged = self._staged_count()
        if staged == 0:
            # Said here, in our words, instead of Git's "no changes added to commit".
            self.say("Nothing staged. Press space to stage the file, a to stage all.", "error")
            return
        summary_input = self.query_one("#summary", Input)
        summary = summary_input.value.strip()
        if not summary:
            self.say("Write a summary first (c).", "error")
            return
        self._clear_message()

        def commit() -> str:
            self.repo.commit(summary)
            self.app.call_from_thread(summary_input.clear)
            self.app.call_from_thread(self.action_focus_changes)
            return f"Committed {_plural(staged, 'file')}: {summary}"

        self.run_git(commit)
