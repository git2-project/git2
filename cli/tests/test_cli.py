from typer.testing import CliRunner

from git2cli import __version__, cli

from .tui.gitrepo import make_repo

runner = CliRunner()


def test_version_prints_and_does_not_open_the_tui(monkeypatch):
    opened = []
    monkeypatch.setattr(cli.Git2App, "run", lambda self: opened.append(self))
    result = runner.invoke(cli.app, ["--version"])
    assert result.exit_code == 0
    assert result.stdout.strip() == f"git2 {__version__}"
    assert opened == []


def test_no_arguments_opens_the_tui(monkeypatch):
    opened = []
    monkeypatch.setattr(cli.Git2App, "run", lambda self: opened.append(self))
    result = runner.invoke(cli.app, [])
    assert result.exit_code == 0
    assert len(opened) == 1


def test_no_arguments_opens_the_repository_of_the_current_directory(monkeypatch, tmp_path):
    repo = make_repo(tmp_path)
    (repo / "sub").mkdir()
    monkeypatch.chdir(repo / "sub")
    opened = []
    monkeypatch.setattr(cli.Git2App, "run", lambda self: opened.append(self))
    runner.invoke(cli.app, [])
    assert opened[0].local_repo.root == repo.resolve()


def test_no_arguments_outside_a_repository_opens_without_one(monkeypatch, tmp_path):
    monkeypatch.chdir(tmp_path)
    opened = []
    monkeypatch.setattr(cli.Git2App, "run", lambda self: opened.append(self))
    runner.invoke(cli.app, [])
    assert opened[0].local_repo is None
