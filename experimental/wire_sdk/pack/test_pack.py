"""Tests for both layers of the portable source representation."""

import unittest
from pathlib import Path
from unittest.mock import patch

from . import decode, encode, verify
from .__main__ import SKIP, measure


class TestPack(unittest.TestCase):
    def test_round_trip(self):
        files = {
            "a.py": b"def a():\r\n    return ''\r\n",
            "b.go": b"package b\n// preserved\nfunc f() { println(1) }",
            "empty.py": b"",
            "spaces/π.py": "π = 'π'\n".encode(),
            "opaque.py": b"# encoding: latin-1\nname = '\xe9'",
        }
        for templates in (False, True):
            blob, _ = encode(files, templates=templates)
            self.assertEqual(decode(blob), files)
            self.assertEqual(encode(files, templates=templates)[0], blob)

    def test_exact_and_parameterized_sharing(self):
        files = {
            "a.py": b"    return self.fetch(uid)\n    return self.fetch(uid)\n",
            "b.py": b"    return self.load(key)\n",
        }
        report = measure(files)
        self.assertEqual(report["exact"]["duplicate_lines"], 1)
        stats = report["templates"]
        self.assertEqual(stats["distinct_shapes"], 1)
        self.assertEqual(stats["distinct_lines_using_those_templates"], 2)
        self.assertEqual(stats["argument_occurrences"], 4)
        self.assertEqual(stats["verified_files"], 2)

    def test_repeated_long_index_and_empty_templates(self):
        code = b"".join(f"value{i} = {i}\n".encode() for i in range(300))
        for files in (
            {"x.py": code + code},
            {"x.py": b"\n# comment\n"},
            {"empty.go": b""},
        ):
            blob, _ = encode(files, templates=True)
            self.assertEqual(decode(blob), files)

    def test_scope(self):
        for path in (
            "core/internal/monitor/symon.go",
            "core/internal/leet/testhelpers.go",
            "core/internal/api/send_test.go",
            "core/internal/filestream/metricsbatch/testfixtures/fixtures.go",
            "core/pkg/service_go_proto/wandb_api.pb.go",
            "wandb/vendor/pkg/module.py",
            "wandb/apis/_generated/operations.py",
        ):
            self.assertIsNotNone(SKIP.search(path))
        self.assertIsNone(SKIP.search("core/internal/stream/handler.go"))
        self.assertIsNone(SKIP.search("wandb/sdk/wandb_run.py"))
        self.assertIsNone(SKIP.search("core/internal/leet/model.go"))

    def test_coverage_only_counts_reconstructed_paths(self):
        files = {"wandb/a.py", "wandb/b.py", "core/a.go", "core/b.go"}
        profile = """mode: set
github.com/wandb/wandb/core/a.go:1.1,2.2 4 7
github.com/wandb/wandb/core/a.go:3.1,3.3 2 0
github.com/wandb/wandb/core/b.go:1.1,2.2 0 1
example.org/vendor/a.go:1.1,2.2 11 1
"""
        with (
            patch.object(verify, "_go"),
            patch.object(Path, "read_text", return_value=profile),
        ):
            counts = verify._reach(Path("."), files, {"wandb/a.py": 5, "tests/t.py": 8})
        self.assertEqual(counts["python_lines_hit"], 5)
        self.assertEqual(counts["go_files_hit"], 1)
        self.assertEqual(counts["go_statements_hit"], 4)
        self.assertEqual(counts["go_statements_in_profile"], 6)

    def test_invalid_inputs(self):
        with self.assertRaises(ValueError):
            decode(b"other")
        for marker in (b"\x00", b"\x01"):
            with self.assertRaises(ValueError):
                encode({"x.py": marker}, templates=True)
