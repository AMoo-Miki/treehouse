#!/usr/bin/env python3
"""Plan a direct SemVer release from Conventional Commits."""

from __future__ import annotations

import argparse
import json
import re
import subprocess
from pathlib import Path
from typing import NamedTuple


VERSION_TAG = re.compile(r"^v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$")
BREAKING_HEADER = re.compile(r"^[a-z][a-z0-9-]*(?:\([^)\r\n]+\))?!:")
FEAT_HEADER = re.compile(r"^feat(?:\([^)\r\n]+\))?:")
FIX_HEADER = re.compile(r"^fix(?:\([^)\r\n]+\))?:")
BREAKING_FOOTER = re.compile(r"^BREAKING CHANGE:\s*\S", re.MULTILINE)


class Commit(NamedTuple):
    sha: str
    subject: str
    body: str


def run_git(*args: str, cwd: Path) -> str:
    result = subprocess.run(
        ["git", *args],
        cwd=cwd,
        check=True,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
    )
    return result.stdout.strip()


def parse_version_tag(tag: str) -> tuple[int, int, int] | None:
    match = VERSION_TAG.fullmatch(tag)
    if match is None:
        return None
    return tuple(int(part) for part in match.groups())


def commit_bump(commit: Commit) -> int:
    if BREAKING_HEADER.match(commit.subject) or BREAKING_FOOTER.search(commit.body):
        return 3
    if FEAT_HEADER.match(commit.subject):
        return 2
    if FIX_HEADER.match(commit.subject):
        return 1
    return 0


def bump_version(version: tuple[int, int, int], bump: int) -> tuple[int, int, int]:
    major, minor, patch = version
    if bump == 3:
        return major + 1, 0, 0
    if bump == 2:
        return major, minor + 1, 0
    if bump == 1:
        return major, minor, patch + 1
    return version


def commits_between(base_ref: str, head: str, cwd: Path) -> list[Commit]:
    hashes = run_git(
        "log",
        "--reverse",
        "--format=%H",
        f"{base_ref}..{head}",
        "--",
        cwd=cwd,
    ).splitlines()
    commits: list[Commit] = []
    for sha in hashes:
        subject = run_git("show", "-s", "--format=%s", sha, cwd=cwd)
        body = run_git("show", "-s", "--format=%b", sha, cwd=cwd)
        commits.append(Commit(sha, subject, body))
    return commits


def release_plan(
    *,
    head: str,
    initial_version: tuple[int, int, int],
    initial_ref: str,
    cwd: Path,
) -> tuple[dict[str, str], list[Commit]]:
    if re.fullmatch(r"[0-9a-fA-F]{40}", head) is None:
        raise ValueError("head must be a full 40-character commit ID")

    head = run_git("rev-parse", "--verify", f"{head}^{{commit}}", cwd=cwd)
    tags: list[tuple[tuple[int, int, int], str, str]] = []
    for tag in run_git("tag", "--merged", head, "--list", "v*", cwd=cwd).splitlines():
        version = parse_version_tag(tag)
        if version is None:
            continue
        tag_commit = run_git("rev-list", "-n", "1", tag, cwd=cwd)
        tags.append((version, tag, tag_commit))
    tags.sort(reverse=True)

    retry = bool(tags and tags[0][2] == head)
    if retry:
        version, tag_name, _ = tags[0]
        base_ref = tags[1][1] if len(tags) > 1 else initial_ref
        commits = commits_between(base_ref, head, cwd)
        return {
            "release": "true",
            "retry": "true",
            "version": ".".join(str(part) for part in version),
            "tag_name": tag_name,
            "base_ref": base_ref,
            "head": head,
        }, commits

    if tags:
        current_version, base_ref, _ = tags[0]
    else:
        current_version = initial_version
        base_ref = initial_ref

    ancestor = subprocess.run(
        ["git", "merge-base", "--is-ancestor", base_ref, head],
        cwd=cwd,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
        check=False,
    )
    if ancestor.returncode != 0:
        raise ValueError(f"release base {base_ref!r} is not an ancestor of {head}")

    commits = commits_between(base_ref, head, cwd)
    bump = max((commit_bump(commit) for commit in commits), default=0)
    if bump == 0:
        return {
            "release": "false",
            "retry": "false",
            "version": "",
            "tag_name": "",
            "base_ref": base_ref,
            "head": head,
        }, commits

    version = bump_version(current_version, bump)
    version_text = ".".join(str(part) for part in version)
    return {
        "release": "true",
        "retry": "false",
        "version": version_text,
        "tag_name": f"v{version_text}",
        "base_ref": base_ref,
        "head": head,
    }, commits


def write_notes(path: Path, result: dict[str, str], commits: list[Commit]) -> None:
    lines = [f"## Treehouse {result['tag_name']}", ""]
    visible = [
        commit
        for commit in commits
        if not commit.subject.startswith("Merge pull request ")
    ]
    if visible:
        lines.extend(f"- {commit.subject} (`{commit.sha[:7]}`)" for commit in visible)
    else:
        lines.append("- Rebuilt release assets for this commit.")
    path.write_text("\n".join(lines) + "\n", encoding="utf-8")


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--head", required=True)
    parser.add_argument("--initial-version", required=True)
    parser.add_argument("--initial-ref", required=True)
    parser.add_argument("--github-output", type=Path, required=True)
    parser.add_argument("--notes", type=Path, required=True)
    parser.add_argument("--repo", type=Path, default=Path.cwd())
    args = parser.parse_args()

    parsed_initial = parse_version_tag(f"v{args.initial_version}")
    if parsed_initial is None:
        raise ValueError("--initial-version must be strict X.Y.Z SemVer")

    result, commits = release_plan(
        head=args.head,
        initial_version=parsed_initial,
        initial_ref=args.initial_ref,
        cwd=args.repo,
    )
    with args.github_output.open("a", encoding="utf-8") as output:
        for key, value in result.items():
            output.write(f"{key}={value}\n")
    if result["release"] == "true":
        write_notes(args.notes, result, commits)
    print(json.dumps(result, sort_keys=True))


if __name__ == "__main__":
    main()
