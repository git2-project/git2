"""Real Git repositories in tmp_path for the TUI tests (no network)."""

import subprocess
from pathlib import Path


def git(repo: Path, *args: str) -> str:
    result = subprocess.run(["git", *args], cwd=repo, check=True, capture_output=True, text=True)
    return result.stdout


def make_repo(root: Path) -> Path:
    """A repository with one commit (README.md and app.py) and an identity."""
    repo = root / "billing-service"
    repo.mkdir()
    git(repo, "init", "-q", "-b", "main")
    git(repo, "config", "user.name", "Ada")
    git(repo, "config", "user.email", "ada@example.com")
    git(repo, "config", "commit.gpgsign", "false")
    (repo / "README.md").write_text("# billing\n")
    (repo / "app.py").write_text("total = 1\n")
    git(repo, "add", "-A")
    git(repo, "commit", "-q", "-m", "first")
    return repo
