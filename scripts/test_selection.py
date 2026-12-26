"""Regression tests for local test selection. No external services required."""
import contextlib
import io
import os
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from test_changed import changed, select
import agent_context
import check_docs
import check_summary


class Selection(unittest.TestCase):
    def test_scopes(self):
        for path, expected in {
            "docs/en/api.md": "docs-check",
            "backend/permissions.go": "test-rbac",
            "backend/profile.go": "test",
            "backend/migrations/history.sql": "test test-postgres",
            "backend/admin_actions.go": "test test-postgres",
            "backend/audit.go": "test test-postgres",
            "backend/permission_store_test.go": "test-postgres",
            "frontend/static/style.css": "test-ui",
            "frontend/static/locales/en.js": "locales-check",
            "frontend/static/permissions.js": "locales-check test-rbac test-ui",
            "tests/integration_test.go": "test-integration",
            "monitoring/ageui.json": "monitoring-test",
            "internal/health/status.go": "check",
            "new-directory/file": "check",
        }.items():
            with self.subTest(path=path):
                self.assertEqual(select([path]), expected.split())

    def test_combined(self):
        paths = ["backend/permissions.go", "backend/jobs.go", "frontend/static/locales/ru.js",
                 "frontend/static/style.css", "frontend/static/jobs.js", "README.md"]
        self.assertEqual(select(paths), ["docs-check", "test", "test-ui"])
        self.assertEqual(select(["backend/jobs.go"], {"backend/jobs.go"}), ["docs-check", "test"])
        self.assertEqual(select([]), [])

    def test_local_links(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(check_docs, "ROOT", Path(tmp).resolve()):
            doc = Path(tmp) / "notes.md"
            doc.write_text("# Мой проект\n[ok](#мой-проект) [web](https://example.org)\n"
                           "[bad](missing.md)\n[bad](#missing)\n")
            self.assertEqual(len(list(check_docs.errors(doc))), 2)


class GitWorkspace(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.addCleanup(os.chdir, Path.cwd())
        os.chdir(tmp.name)
        # Never inherit an outer repository or its index from a Git hook.
        env = patch.dict(os.environ, {k: v for k, v in os.environ.items()
                                     if not k.startswith("GIT_")}, clear=True)
        env.start()
        self.addCleanup(env.stop)
        self.git("init", "-q")

    @staticmethod
    def git(*args):
        subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.org",
                        "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", *args],
                       check=True, stdout=subprocess.DEVNULL)

    def test_handoff(self):
        with contextlib.redirect_stdout(io.StringIO()) as output:
            Path(".gitignore").write_text("/HANDOFF.md\n")
            Path("HANDOFF.example.md").write_text("# Example\n")
            self.git("add", ".")
            self.git("commit", "-qm", "base")
            agent_context.show()
            self.assertFalse(Path("HANDOFF.md").exists())
            agent_context.save()
            self.assertEqual(agent_context.notes()[1], "# Example\n")
            self.assertEqual(agent_context.snapshot()[1], [])
            body = "Next step\n" * 70 + "hidden tail"
            Path("HANDOFF.md").write_text(body)
            agent_context.save()
            agent_context.save()
            self.assertEqual(agent_context.notes()[1], body)
            Path("pending").touch()
            agent_context.show()
            self.assertIn("Git state differs", output.getvalue())
            self.assertIn("Truncated", output.getvalue())
            self.assertNotIn("hidden tail", output.getvalue())
            self.assertIn("?? pending", output.getvalue())
            Path("HANDOFF.md").unlink()
            Path("HANDOFF.md").symlink_to("HANDOFF.example.md")
            with self.assertRaises(SystemExit):
                agent_context.save()

    def test_git_paths(self):
        git = self.git
        Path(".gitignore").write_text("ignored\n")
        Path("one").write_text("old")
        Path("two").write_text("old")
        git("add", ".")
        git("commit", "-qm", "base")
        git("tag", "base")
        self.assertEqual(changed(), set())
        Path("committed").write_text("new")
        git("add", "committed")
        git("commit", "-qm", "branch")
        git("mv", "one", "renamed file")
        Path("two").unlink()
        Path("untracked\nfile").touch()
        Path("ignored").touch()
        expected = {"one", "renamed file", "two", "untracked\nfile"}
        self.assertEqual(changed(), expected)
        self.assertEqual(changed("base"), expected | {"committed"})


class Summary(unittest.TestCase):
    def simulate(self, results, verbose=False):
        output = io.StringIO()
        with tempfile.TemporaryDirectory() as tmp:
            def invoke(args, **kwargs):
                code, text = results[args[-1]]
                kwargs["stdout"].write(text.encode())
                return subprocess.CompletedProcess(args, code)

            with patch.object(check_summary.tempfile, "mkdtemp", return_value=tmp), \
                    patch.object(subprocess, "run", side_effect=invoke) as run, \
                    patch.dict(os.environ, VERBOSE="1" if verbose else "0"), \
                    contextlib.redirect_stdout(output):
                status = check_summary.run(list(results) * 2)
            self.assertEqual(run.call_count, len(results))
            for name, (_, text) in results.items():
                self.assertEqual((Path(tmp) / (name + ".log")).read_text(), text)
        return status, output.getvalue()

    def test_failure_is_short_and_does_not_stop_later_checks(self):
        status, output = self.simulate({
            "test": (2, "--- FAIL: TestExample\n" + "unrelated noise\n" * 100),
            "vet": (0, "details\n"),
        })
        self.assertEqual(status, 1)
        self.assertIn("TestExample", output)
        self.assertNotIn("noise", output)
        self.assertIn("PASS", output)
        self.assertNotIn("details", output)

    def test_skip_counts_and_verbose(self):
        status, output = self.simulate({
            "test-rbac": (0, "--- PASS: TestOne\n--- SKIP: TestTwo\n"),
            "test-integration": (0, "--- SKIP: TestHA\n"),
        }, verbose=True)
        self.assertEqual(status, 0)
        self.assertIn("1 skipped", output)
        self.assertIn("TestOne", output)
        self.assertRegex(output, r"test-integration +SKIP")

    def test_missing_tests_and_invalid_goals(self):
        status, output = self.simulate({"test-ui": (0, "no tests to run")})
        self.assertEqual(status, 1)
        self.assertIn("No Go tests matched", output)
        with self.assertRaises(SystemExit):
            check_summary.run(["check-summary"])


if __name__ == "__main__":
    unittest.main()
