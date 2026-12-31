"""Regression tests for bilingual documentation navigation."""
import unittest
from pathlib import Path
from unittest.mock import patch

from check_docs import errors


class NavigationTest(unittest.TestCase):
    page = Path("docs/en/api.md")
    translation = Path("docs/ru/api.md")
    index = Path("docs/en/README.md")

    def test_missing_translation(self):
        issues = list(errors(self.page, {self.page}))
        self.assertIn("missing translation docs/ru/api.md", issues[0])

    def test_wrong_switch_and_fenced_example(self):
        content = "[Russian](../ru/agent.md)\n```\n[Russian](../ru/api.md)\n```"
        with patch.object(Path, "read_text", return_value=content):
            issues = list(errors(self.page, {self.page, self.translation}))
        self.assertIn("missing language switch to docs/ru/api.md", issues[0])

    def test_incomplete_index(self):
        files = {self.index, Path("docs/ru/README.md"), self.page}
        with patch.object(Path, "read_text", return_value="[Russian](../ru/README.md)"):
            issues = list(errors(self.index, files))
        self.assertIn("missing index link to docs/en/api.md", issues[0])


if __name__ == "__main__":
    unittest.main()
