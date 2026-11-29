"""The terminal UI's App. Inside a Git repository it opens the Changes screen;
the other screens (sign-in, branches, repositories, merge requests) are the
next TUI items (git2#45, #47 to #49)."""

from textual.app import App, ComposeResult
from textual.widgets import Footer, Header, Static

from git2cli.tui.changes import ChangesScreen
from git2cli.tui.ports import LocalRepo


class Git2App(App[None]):
    """git2's full-screen terminal UI. ``ctrl+q`` quits (Textual's default)."""

    TITLE = "git2"

    def __init__(self, local_repo: LocalRepo | None = None) -> None:
        super().__init__()
        self.local_repo = local_repo

    def compose(self) -> ComposeResult:
        yield Header()
        if self.local_repo is None:
            # The repository list (git2#48) becomes the home screen here.
            yield Static("Not inside a Git repository. Run git2 in a clone.", id="no-repo")
        yield Footer()

    def on_mount(self) -> None:
        if self.local_repo is not None:
            self.push_screen(ChangesScreen(self.local_repo))
