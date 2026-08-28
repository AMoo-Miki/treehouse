import subprocess
import tempfile
import unittest
from pathlib import Path

from next_release import release_plan


class NextReleaseTest(unittest.TestCase):
    def setUp(self) -> None:
        self.temp = tempfile.TemporaryDirectory()
        self.repo = Path(self.temp.name)
        self.git("init", "-q")
        self.git("config", "user.name", "Release Test")
        self.git("config", "user.email", "release-test@example.invalid")
        self.baseline = self.commit("chore(main): release 2.3.0")

    def tearDown(self) -> None:
        self.temp.cleanup()

    def git(self, *args: str) -> str:
        return subprocess.run(
            ["git", *args],
            cwd=self.repo,
            check=True,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
        ).stdout.strip()

    def commit(self, subject: str, body: str = "") -> str:
        marker = self.repo / "history.txt"
        previous = marker.read_text(encoding="utf-8") if marker.exists() else ""
        marker.write_text(previous + subject + "\n", encoding="utf-8")
        self.git("add", "history.txt")
        command = ["commit", "-q", "-m", subject]
        if body:
            command.extend(["-m", body])
        self.git(*command)
        return self.git("rev-parse", "HEAD")

    def plan(self, head: str) -> dict[str, str]:
        result, _ = release_plan(
            head=head,
            initial_version=(2, 3, 0),
            initial_ref=self.baseline,
            cwd=self.repo,
        )
        return result

    def test_feature_bumps_minor(self) -> None:
        head = self.commit("feat(pool): add exact-base leases")
        result = self.plan(head)
        self.assertEqual(result["tag_name"], "v2.4.0")
        self.assertEqual(result["retry"], "false")

    def test_fix_bumps_patch(self) -> None:
        head = self.commit("fix(pool): preserve blocked slots")
        self.assertEqual(self.plan(head)["tag_name"], "v2.3.1")

    def test_breaking_header_bumps_major(self) -> None:
        head = self.commit("feat(pool)!: replace lease format")
        self.assertEqual(self.plan(head)["tag_name"], "v3.0.0")

    def test_breaking_footer_bumps_major(self) -> None:
        head = self.commit(
            "fix(pool): change lease format",
            "BREAKING CHANGE: old lease records are unsupported",
        )
        self.assertEqual(self.plan(head)["tag_name"], "v3.0.0")

    def test_non_releasable_commits_do_not_release(self) -> None:
        head = self.commit("ci: trigger workflows")
        self.assertEqual(self.plan(head)["release"], "false")

    def test_existing_head_tag_is_retryable(self) -> None:
        head = self.commit("feat(pool): add exact-base leases")
        self.git("tag", "--no-sign", "v2.4.0", head)
        result = self.plan(head)
        self.assertEqual(result["release"], "true")
        self.assertEqual(result["retry"], "true")
        self.assertEqual(result["tag_name"], "v2.4.0")

    def test_latest_tag_is_next_release_baseline(self) -> None:
        release = self.commit("feat(pool): add exact-base leases")
        self.git("tag", "--no-sign", "v2.4.0", release)
        head = self.commit("fix(pool): preserve blocked slots")
        self.assertEqual(self.plan(head)["tag_name"], "v2.4.1")


if __name__ == "__main__":
    unittest.main()
