# git2 CLI and terminal UI

The `git2` command (WBS-14.1) and its full-screen terminal UI (WBS-14.2). Design: [`docs/design/tui-v0.md`](../docs/design/tui-v0.md).

Python 3.11+, managed with [uv](https://docs.astral.sh/uv/). Needs Git 2.23 or newer on `PATH` for anything that touches a working copy; without it the command still starts.

| Package | What it holds |
|---|---|
| `git2cli.gitops` | Local Git through GitPython: status, diff, stage, commit, branches, push, pull, clone. The TUI and the commands both use it; every failure is a `ports.GitError` with Git's own message, or a subclass of it for a case a screen handles on its own (wrong password, refused push, conflict, timeout, cancel). Long operations take a `cancel` event |
| `git2cli.auth` | The credential file and the session that refreshes tokens |
| `git2cli.tui` | The Textual terminal UI |
| `git2cli.ports` | The types the TUI codes against (`LocalRepo`, `Credentials`, `Branch`, `RepoStatus`, `GitError` and its subclasses) |

| Task | Command (in `cli/`) |
|---|---|
| Install for development | `uv sync` |
| Run | `uv run git2` (no arguments opens the terminal UI) |
| Test | `uv run pytest` · one test: `uv run pytest tests/tui/test_app.py::test_ctrl_q_quits` |
| Lint and format check | `uv run ruff check .` · `uv run ruff format --check .` |
| Install like a user | `pipx install ./cli` (from the repo root) |

All tests live in `tests/`, mirroring `src/git2cli/`.
