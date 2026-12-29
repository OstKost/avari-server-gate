#!/usr/bin/env python3
"""Unit tests for documentation link validation (malformed links and code)."""

from __future__ import annotations

import importlib.util
import tempfile
import unittest
from pathlib import Path

SCRIPT = Path(__file__).resolve().with_name("check_docs.py")
SPEC = importlib.util.spec_from_file_location("check_docs", SCRIPT)
assert SPEC and SPEC.loader
check_docs = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(check_docs)


class CheckDocsTests(unittest.TestCase):
    def test_missing_closing_bracket_is_reported_with_valid_neighbors(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "ok.md").write_text("# ok\n", encoding="utf-8")
            (root / "index.md").write_text(
                "Start [ok](ok.md) then [`bad.md`(missing.md) after [also ok](ok.md).\n",
                encoding="utf-8",
            )
            errors, count = check_docs.check_links(root)
            self.assertEqual(count, 2)
            malformed = [e for e in errors if "malformed Markdown link" in e]
            self.assertEqual(len(malformed), 1, errors)
            self.assertIn("index.md:1", malformed[0])
            self.assertEqual(
                [e for e in errors if "missing target" in e and "ok.md" in e], []
            )

    def test_missing_closing_bracket_without_backticks_is_reported(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "index.md").write_text(
                "See [Plain text(missing.md) and [valid](ok.md).\n", encoding="utf-8"
            )
            (root / "ok.md").write_text("# ok\n", encoding="utf-8")
            errors, _ = check_docs.check_links(root)
            self.assertTrue(
                any("malformed Markdown link" in e for e in errors), errors
            )

    def test_code_is_not_reported_as_malformed_or_missing(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "index.md").write_text(
                "Inline `[broken(missing.md)` and `[also](missing.md)` are code.\n"
                "\n"
                "```markdown\n"
                "[broken(missing.md)\n"
                "[valid](missing.md)\n"
                "```\n"
                "\n"
                "Prose with [parentheses (example)](ok.md) is a valid link.\n",
                encoding="utf-8",
            )
            (root / "ok.md").write_text("# ok\n", encoding="utf-8")
            errors, _ = check_docs.check_links(root)
            self.assertEqual(errors, [])

    def test_valid_links_are_still_validated(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "index.md").write_text(
                "[valid](ok.md) and [missing](missing.md).\n", encoding="utf-8"
            )
            (root / "ok.md").write_text("# ok\n", encoding="utf-8")
            errors, _ = check_docs.check_links(root)
            self.assertTrue(any("missing target 'missing.md'" in e for e in errors))


if __name__ == "__main__":
    unittest.main()
