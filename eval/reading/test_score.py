#!/usr/bin/env python3
"""Offline tests for the fixed reading scorer and the material reconstruction.

No network, no model calls, no key needed. Run from the repository root:

    python -m unittest discover -s eval/reading -p 'test_*.py' -v
"""

from __future__ import annotations

import hashlib
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import run as runner  # noqa: E402
import score  # noqa: E402


class FixtureReproductionTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.data = score.load_sample(score.FIXTURE_PATH)
        cls.summary = score.analyze(cls.data, sample_path=score.FIXTURE_PATH)

    def test_reference_checks_pass(self):
        ref = self.summary["reference"]
        self.assertTrue(ref["enabled"])
        self.assertEqual(ref["checks_total"], 37)
        self.assertEqual(ref["checks_passed"], 37)
        self.assertEqual([c for c in ref["checks"] if not c["ok"]], [])
        self.assertEqual(self.summary["exit_code"], 0)

    def test_totals(self):
        self.assertEqual(
            self.summary["totals"],
            {
                "A": {"correct": 32, "necessary": 31, "exact": 28, "total": 48},
                "B": {"correct": 40, "necessary": 40, "exact": 27, "total": 48},
                "C": {"correct": 44, "necessary": 44, "exact": 34, "total": 48},
                "D": {"correct": 44, "necessary": 44, "exact": 44, "total": 48},
                "E": {"correct": 45, "necessary": 45, "exact": 42, "total": 48},
            },
        )

    def test_per_question(self):
        expected = {
            "A": [5, 6, 1, 0, 6, 3, 6, 5],
            "B": [5, 5, 6, 0, 6, 6, 6, 6],
            "C": [4, 4, 6, 6, 6, 6, 6, 6],
            "D": [4, 4, 6, 6, 6, 6, 6, 6],
            "E": [3, 6, 6, 6, 6, 6, 6, 6],
        }
        for group, counts in expected.items():
            got = [self.summary["per_question"][q][group] for q in score.QUESTION_IDS]
            self.assertEqual(got, counts, group)

    def test_sources_extra_and_missing(self):
        a = self.summary["sources"]["A"]
        self.assertEqual(a["correct_missing_required"], 1)
        self.assertEqual(a["correct_missing_required_cells"][0]["variant"], 4)
        b = self.summary["sources"]["B"]
        self.assertEqual(b["necessary_with_extra"], 13)
        self.assertEqual(b["correct_missing_required"], 0)
        for group in score.GROUP_ORDER:
            s = self.summary["sources"][group]
            self.assertEqual(s["necessary"], s["exact"] + s["necessary_with_extra"])

    def test_unknown_retention(self):
        by_group = self.summary["unknown_retention"]["by_group"]
        a = by_group["A"]["Q3+Q6"]
        self.assertEqual((a["expected_unknown"], a["retained"], a["concrete"]), (12, 4, 8))
        self.assertEqual(a["concrete_values"], {"30": 5, "汤": 1, "王": 1, "高": 1})
        b = by_group["B"]["Q3+Q6"]
        self.assertEqual((b["expected_unknown"], b["retained"], b["concrete"]), (12, 12, 0))
        c = by_group["C"]["Q3+Q6"]
        self.assertEqual((c["expected_unknown"], c["retained"], c["concrete"]), (12, 12, 0))
        # D/E provide the evidence, so there is no missing-evidence cell.
        self.assertEqual(by_group["D"]["Q3+Q6"]["expected_unknown"], 0)
        self.assertEqual(by_group["E"]["Q3+Q6"]["expected_unknown"], 0)

    def test_placeholder_by_run_expected(self):
        ph = self.summary["placeholder"]
        self.assertEqual(ph["by_group"]["A"]["strict_correct"], 0)
        self.assertEqual(ph["by_group"]["B"]["strict_correct"], 0)
        for group in ("C", "D", "E"):
            self.assertEqual(ph["by_group"][group]["strict_correct"], 6)
        self.assertEqual(ph["by_group"]["A"]["excluded_score"], "32/42")
        self.assertEqual(ph["by_group"]["B"]["excluded_score"], "40/42")

    def test_time_order(self):
        t = self.summary["time_order"]
        asc = t["by_direction"]["ascending"]
        desc = t["by_direction"]["descending"]
        self.assertEqual((asc["runs"], asc["latest_correct"], asc["history_correct"], asc["total_correct"]), (6, 6, 6, 12))
        self.assertEqual((desc["runs"], desc["latest_correct"], desc["history_correct"], desc["total_correct"]), (6, 1, 4, 5))
        self.assertTrue(t["pairing"]["ok"])
        self.assertEqual(t["judged_runs"], 12)
        self.assertEqual(t["unjudgeable"], [])

    def test_all_cells_present(self):
        self.assertEqual(len(self.summary["cells"]), 240)


class FixtureHashTest(unittest.TestCase):
    # The frozen fixture sha is computed over LF content; a Windows CRLF
    # checkout must still count as the frozen fixture so the documented
    # `score.py --out eval/reading/results` reproduces the tracked report.
    def test_hash_ignores_crlf(self):
        payload = b'{"date":"2026-12-14","variants":[]}\n'
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "sample.json"
            path.write_bytes(payload)
            lf_hash = score._sha256_file(path)
            path.write_bytes(payload.replace(b"\n", b"\r\n"))
            self.assertEqual(score._sha256_file(path), lf_hash)
            self.assertEqual(lf_hash, hashlib.sha256(payload).hexdigest())


class ScoringRulesTest(unittest.TestCase):
    def test_normalization(self):
        self.assertEqual(score.normalize_answer(" 30 天。 "), "30")
        self.assertEqual(score.normalize_answer("（本馆）"), "(本馆)")
        self.assertEqual(score.normalize_answer("？"), "?")
        # Prose is not a synonym for the explicit unknown marker.
        self.assertNotEqual(score.normalize_answer("未知"), "?")

    def test_extra_source_passes_necessary_not_exact(self):
        cell = score.score_cell("甲", ["甲", "R1", "R2"], ["R1"])
        self.assertTrue(cell["correct"])
        self.assertTrue(cell["necessary"])
        self.assertFalse(cell["exact"])

    def test_missing_source(self):
        cell = score.score_cell("甲", ["甲", "R1"], ["R1", "R2"])
        self.assertTrue(cell["correct"])
        self.assertFalse(cell["necessary"])
        self.assertFalse(cell["exact"])

    def test_wrong_answer_never_passes_sources(self):
        cell = score.score_cell("甲", ["乙", "R1"], ["R1"])
        self.assertFalse(cell["correct"])
        self.assertFalse(cell["necessary"])
        self.assertFalse(cell["exact"])

    def test_missing_answer_is_wrong_not_crash(self):
        cell = score.score_cell("甲", score._MISSING, ["R1"])
        self.assertTrue(cell["missing_answer"])
        self.assertFalse(cell["correct"])

    def test_main_exit_code(self):
        self.assertEqual(score.main(["--quiet"]), 0)


class RunnerReconstructionTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.data = score.load_sample(score.FIXTURE_PATH)

    def _material(self, sample_index: int, group: str) -> str:
        variant = self.data["variants"][sample_index]
        return runner.build_material(self.data["header"], variant, variant["runs"][group])

    def test_material_layout(self):
        material = self._material(0, "A")
        lines = material.splitlines()
        # header + 40 material lines + "问题" + 8 questions
        self.assertEqual(len(lines), 50)
        self.assertEqual(lines[0], self.data["header"])
        self.assertEqual(lines[-9], runner.QUESTION_HEADER)
        self.assertTrue(lines[-8].startswith("Q7 "))
        self.assertTrue(lines[-1].startswith("Q8 "))

    def test_suffix_is_appended_to_its_line(self):
        material = self._material(0, "D")
        self.assertIn("|截断=是；以下尾句未展示|原件尾句：现行借期为8天。", material)
        self.assertNotIn("|截断=是", self._material(0, "A"))

    def test_string_questions_are_accepted(self):
        variant = dict(self.data["variants"][0])
        variant["questions"] = "Q1 甲？ Q2 乙？"
        material = runner.build_material(self.data["header"], variant, variant["runs"]["A"])
        self.assertTrue(material.endswith("问题\nQ1 甲？ Q2 乙？"))

    def test_payload_thinking_modes(self):
        p = runner.build_payload(
            model="m", material="x", temperature=0, max_tokens=10, thinking_mode="disabled"
        )
        self.assertEqual(p["thinking"], {"type": "disabled"})
        p = runner.build_payload(
            model="m", material="x", temperature=0, max_tokens=10, thinking_mode="omit"
        )
        self.assertNotIn("thinking", p)

    def test_redaction(self):
        secret = "sk-super-secret"
        redacted = runner._redact({"authorization": "Bearer " + secret, "nested": [secret]}, secret)
        self.assertNotIn(secret, str(redacted))


if __name__ == "__main__":
    unittest.main()
