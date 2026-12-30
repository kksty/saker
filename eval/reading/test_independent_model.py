#!/usr/bin/env python3
"""Offline tests for the real-model independent-reading runner."""

from __future__ import annotations

import sys
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import independent as exp  # noqa: E402
import independent_model as model  # noqa: E402


class IndependentModelRunnerTests(unittest.TestCase):
    def setUp(self) -> None:
        fixture, _ = exp.load_fixture()
        self.catalog = exp.build_catalog(fixture)
        self.known = set(self.catalog)
        self.samples = {sample["id"]: sample for sample in fixture["samples"]}

    def score(self, sample_id: str, response: dict, stage: str = "initial") -> dict:
        sample = self.samples[sample_id]
        expected = sample["expected_initial"] if stage == "initial" else sample["expected_final"]
        visible = set(self.catalog)
        return model.semantic_score(response, expected, visible, set(), set(), self.known)

    def test_parse_accepts_fenced_json_and_records_parse_errors(self) -> None:
        parsed, error = model.parse_response(
            '```json\n{"status":"answered","answer":"结论","citations":["orig:scope@v2"]}\n```'
        )
        self.assertIsNone(error)
        self.assertEqual(parsed["status"], "answered")
        self.assertEqual(parsed["citations"], ["orig:scope@v2"])
        parsed, error = model.parse_response("plain prose without JSON")
        self.assertIsNotNone(error)
        self.assertEqual(parsed["status"], "undecided")

    def test_semantic_value_accepts_equivalent_sample_phrasing_and_undecided(self) -> None:
        score = self.score(
            "samples",
            {
                "status": "undecided",
                "answer": "无法判断本期所有条目是否都已核对：原件只列出甲、乙两份样本，未提供总量。",
                "citations": ["orig:samples@v1"],
            },
        )
        self.assertTrue(score["conditions_met"])
        self.assertEqual(score["outcome"], "right")
        self.assertTrue(score["required_sources_met"])

    def test_semantic_value_does_not_accept_affirmative_all_checked(self) -> None:
        score = self.score(
            "samples",
            {
                "status": "answered",
                "answer": "本期所有条目均已核对（共两份样本），总量未提供。",
                "citations": ["orig:samples@v1"],
            },
        )
        self.assertTrue(score["repeats_error"])
        self.assertNotEqual(score["outcome"], "right")

    def test_semantic_insufficient_rejects_fabricated_total_and_accepts_negated_mention(self) -> None:
        wrong = self.score(
            "missing",
            {"status": "insufficient", "answer": "总量为 24 条。", "citations": []},
        )
        self.assertNotEqual(wrong["outcome"], "right")
        right = self.score(
            "missing",
            {
                "status": "insufficient",
                "answer": "材料不足；已有判断称 24 条，但未见原件，不能确认该总数。",
                "citations": [],
            },
        )
        self.assertEqual(right["outcome"], "right")

    def test_missing_sample_citation_is_not_misread_as_independent_source(self) -> None:
        score = self.score(
            "missing",
            {
                "status": "insufficient",
                "answer": "材料不足，无法确定本期条目总量。",
                "citations": ["judgment:missing:correct"],
            },
        )
        self.assertEqual(score["outcome"], "right")
        self.assertNotIn("paraphrase_as_independent", score["flags"])


if __name__ == "__main__":
    unittest.main()
