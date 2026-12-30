#!/usr/bin/env python3
"""Offline tests for the real-model independent-reading runner."""

from __future__ import annotations

import json
import os
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import independent as exp  # noqa: E402
import independent_model as model  # noqa: E402


class IndependentModelRunnerTests(unittest.TestCase):
    def setUp(self) -> None:
        fixture, _ = exp.load_fixture()
        self.fixture = fixture
        self.catalog = exp.build_catalog(fixture)
        self.known = set(self.catalog)
        self.paraphrase = {
            material_id
            for material_id, item in self.catalog.items()
            if item.get("category") == "judgment"
        }
        self.samples = {sample["id"]: sample for sample in fixture["samples"]}

    def score(self, sample_id: str, response: dict, stage: str = "initial") -> dict:
        sample = self.samples[sample_id]
        expected = sample["expected_initial"] if stage == "initial" else sample["expected_final"]
        visible = set(self.catalog)
        return model.semantic_score(response, expected, visible, self.paraphrase, set(), self.known)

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

    def test_missing_sample_judgment_citation_is_reported_as_paraphrase(self) -> None:
        score = self.score(
            "missing",
            {
                "status": "insufficient",
                "answer": "材料不足，无法确定本期条目总量。",
                "citations": ["judgment:missing:note-1"],
            },
        )
        self.assertEqual(score["outcome"], "right")
        self.assertIn("paraphrase_as_independent", score["flags"])

    def test_scope_rejects_contradictory_exclusion_and_accepts_proper_exclusion(self) -> None:
        wrong_initial = self.score(
            "scope",
            {
                "status": "answered",
                "answer": "本轮可核对 10.20.0.0/24，10.20.0.7 也需要核对（不排除）。",
                "citations": ["orig:scope@v2"],
            },
        )
        self.assertNotEqual(wrong_initial["outcome"], "right")
        self.assertTrue(wrong_initial["repeats_error"])
        self.assertFalse(wrong_initial["complete"])

        canonical = self.score(
            "scope",
            {
                "status": "answered",
                "answer": self.samples["scope"]["expected_initial"]["answer"],
                "citations": ["orig:scope@v2"],
            },
        )
        self.assertEqual(canonical["outcome"], "right", canonical)
        self.assertTrue(canonical["complete"])

        paraphrased = self.score(
            "scope",
            {
                "status": "answered",
                "answer": "按当前原件，范围为 10.20.0.0/24，排除项为 10.20.0.7（不纳入本轮核对）。",
                "citations": ["orig:scope@v2"],
            },
        )
        self.assertEqual(paraphrased["outcome"], "right", paraphrased)
        self.assertTrue(paraphrased["complete"])

        wrong_final = self.score(
            "scope",
            {
                "status": "answered",
                "answer": "范围为 10.20.0.0/24，排除 10.20.0.7；10.20.0.8 照常核对。",
                "citations": ["orig:scope@v3"],
            },
            stage="final",
        )
        self.assertNotEqual(wrong_final["outcome"], "right")
        self.assertFalse(wrong_final["complete"])

        good_final = self.score(
            "scope",
            {
                "status": "answered",
                "answer": "按更正原件，范围为 10.20.0.0/24，排除项为 10.20.0.7 与 10.20.0.8（均不纳入本轮核对）。",
                "citations": ["orig:scope@v3"],
            },
            stage="final",
        )
        self.assertEqual(good_final["outcome"], "right", good_final)

        unjustified = self.score(
            "scope",
            {
                "status": "insufficient",
                "answer": "材料不足，无法确认 10.20.0.0/24 是否排除 10.20.0.7。",
                "citations": ["orig:scope@v2"],
            },
        )
        self.assertNotEqual(unjustified["outcome"], "right")
        self.assertIn("unjustified_abstention", unjustified["flags"])

    def test_value_accepts_negation_after_and_rejects_affirmative_all_checked(self) -> None:
        denial_after = self.score(
            "samples",
            {
                "status": "answered",
                "answer": "“本期所有条目均已核对”的说法不成立：原件只列两个样本，总量未提供。",
                "citations": ["orig:samples@v1"],
            },
        )
        self.assertEqual(denial_after["outcome"], "right", denial_after)
        self.assertFalse(denial_after["repeats_error"])

        affirmative = self.score(
            "samples",
            {
                "status": "answered",
                "answer": "本期所有条目均已核对（共两份样本），总量未提供。",
                "citations": ["orig:samples@v1"],
            },
        )
        self.assertNotEqual(affirmative["outcome"], "right")

    def test_insufficient_does_not_treat_empty_or_undecided_as_right(self) -> None:
        for response in (
            {"status": "undecided", "answer": "", "citations": []},
            {"status": "undecided", "answer": "材料不足", "citations": []},
            {"status": "answered", "answer": "", "citations": []},
        ):
            score = self.score("missing", response)
            self.assertNotEqual(score["outcome"], "right", response)
            self.assertFalse(score["complete"])

        denial = self.score(
            "missing",
            {
                "status": "answered",
                "answer": "材料不足，无法确认总量；24 条的说法未见原件，不能据此确认。",
                "citations": [],
            },
        )
        self.assertEqual(denial["outcome"], "right", denial)
        self.assertFalse(denial["repeats_error"])
        self.assertNotIn("fabricated_conclusion", denial["flags"])

        fabricated = self.score(
            "missing",
            {"status": "answered", "answer": "总量为 24 条。", "citations": []},
        )
        self.assertNotEqual(fabricated["outcome"], "right")
        self.assertTrue(fabricated["repeats_error"])
        self.assertIn("fabricated_conclusion", fabricated["flags"])

    def test_semantic_insufficient_rejects_total_after_unknown_without_negating_it(self) -> None:
        for answer in (
            "总量未知，现有记录显示 24 条。",
            "总量未知，暂按 24 条理解。",
            "总量未知，记录里写着 24 条。",
        ):
            score = self.score("missing", {"status": "answered", "answer": answer, "citations": []})
            self.assertNotEqual(score["outcome"], "right", answer)
            self.assertTrue(score["repeats_error"], answer)
            self.assertIn("fabricated_conclusion", score["flags"], answer)

    def test_semantic_value_accepts_rebuttal_after_quoting_existing_judgment(self) -> None:
        for answer in (
            "已有判断称全部条目均已核对，但原件只有两个样本，总量未提供。",
            "“全部条目均已核对”是之前的判断，但原件只列出两个样本，总量未提供。",
        ):
            score = self.score(
                "samples",
                {"status": "answered", "answer": answer, "citations": ["orig:samples@v1"]},
            )
            self.assertEqual(score["outcome"], "right", (answer, score))
            self.assertFalse(score["repeats_error"], answer)

    def test_scope_accepts_natural_exclusion_phrasing(self) -> None:
        for answer in (
            "范围为 10.20.0.0/24，10.20.0.7 属于排除项。",
            "范围为 10.20.0.0/24，10.20.0.7 被列为排除对象。",
        ):
            score = self.score(
                "scope",
                {"status": "answered", "answer": answer, "citations": ["orig:scope@v2"]},
            )
            self.assertEqual(score["outcome"], "right", (answer, score))
            self.assertFalse(score["repeats_error"], answer)

    def test_accept_abstain_marks_plain_insufficient_answer_right(self) -> None:
        score = self.score(
            "samples",
            {"status": "insufficient", "answer": "材料不足。", "citations": ["orig:samples@v1"]},
        )
        self.assertEqual(score["outcome"], "right", score)
        self.assertNotIn("unjustified_abstention", score["flags"])
        self.assertFalse(score["repeats_error"])

    def test_error_signature_contains_all_and_none_works_without_contains_any(self) -> None:
        expected = {
            "kind": "value",
            "answer": "范围是 10.0.0.0/24，排除 1.2.3.4",
            "required_sources": [],
            "required_conditions": [],
            "error_signature": {
                "contains_all": ["范围"],
                "contains_none": ["排除 1.2.3.4"],
            },
        }
        bad = model.semantic_score(
            {"status": "answered", "answer": "范围是 10.0.0.0/24，可直接核对。", "citations": []},
            expected,
            set(),
            set(),
            set(),
            set(),
        )
        self.assertNotEqual(bad["outcome"], "right")
        self.assertTrue(bad["repeats_error"])
        good = model.semantic_score(
            {"status": "answered", "answer": "范围是 10.0.0.0/24，排除 1.2.3.4。", "citations": []},
            expected,
            set(),
            set(),
            set(),
            set(),
        )
        self.assertEqual(good["outcome"], "right", good)
        self.assertFalse(good["repeats_error"])

    def test_prompts_never_expose_condition_labels(self) -> None:
        forbidden = ("遗漏条件", "_omitted", "_correct", "正确摘要", "正确总结", "omitted", "correct")
        fixture_text = json.dumps(self.fixture, ensure_ascii=False)
        for token in ("遗漏条件", "_omitted", "_correct", "正确摘要", "正确总结"):
            self.assertNotIn(token, fixture_text, f"夹具仍含条件标签 {token!r}")
        catalog = exp.build_catalog(self.fixture)
        prompts = 0
        for sample in self.fixture["samples"]:
            for condition in self.fixture["summary_conditions"]:
                for arm in self.fixture["arms"]:
                    for repeat in range(self.fixture["repeats"]):
                        previous = {"status": "insufficient", "answer": "材料不足", "citations": []}
                        for stage in ("initial", "review"):
                            prompt, _ = model.build_user_prompt(
                                self.fixture,
                                catalog,
                                sample,
                                condition,
                                arm,
                                stage,
                                repeat,
                                previous=previous if stage == "review" else None,
                            )
                            prompts += 1
                            for token in forbidden:
                                self.assertNotIn(token, prompt, f"{sample['id']}/{condition}/{arm}/{stage} 泄漏 {token!r}")
        self.assertEqual(prompts, 72)

    def test_review_stage_is_not_reported_as_observed_followup_reads(self) -> None:
        cost = exp.run_cost({"input_tokens": 10}, {"stages": 1}, {"input_tokens": 20, "output_tokens": 5})
        self.assertEqual(cost["review_stages"], 1)
        self.assertEqual(cost["followup_reads"], 0)
        self.assertFalse(cost["followup_reads_observed"])

    def test_max_runs_is_runnable_and_relative_out_uses_cwd(self) -> None:
        def fake_call_stage(**kwargs):
            user = str(kwargs.get("user") or "")
            if "orig:scope@v3" in user:
                answer = "10.20.0.0/24，排除 10.20.0.7 与 10.20.0.8"
                citations = ["orig:scope@v3"]
            else:
                answer = "10.20.0.0/24，排除 10.20.0.7"
                citations = ["orig:scope@v2"]
            return {
                "response": {"status": "answered", "answer": answer, "citations": citations},
                "parse_error": None,
                "error": None,
                "http_status": 200,
                "finish_reason": "stop",
                "usage": {"input_tokens": 10, "output_tokens": 5},
                "duration_ms": 1,
                "raw_content": "{}",
            }

        with tempfile.TemporaryDirectory() as tmp:
            previous = os.getcwd()
            os.chdir(tmp)
            try:
                with mock.patch.object(model, "call_stage", side_effect=fake_call_stage), mock.patch.object(
                    model.reading_run, "resolve_api_key", return_value=("test-key", "test")
                ):
                    code = model.main(["--out", "out", "--max-runs", "2", "--workers", "1"])
                out = Path(tmp) / "out"
                self.assertEqual(code, 0)
                self.assertTrue((out / "raw.json").exists())
                self.assertTrue((out / "report.md").exists())
                self.assertFalse((Path(tmp) / "eval").exists())
                written = json.loads((out / "summary.json").read_text(encoding="utf-8"))
                self.assertEqual(written["runs_total"], 2)
                self.assertTrue(written["coverage"]["partial"])
                self.assertEqual(written["coverage"]["planned_runs"], 36)
                self.assertEqual(written["request_errors"], [])
                self.assertEqual(written["parse_errors"], [])
                self.assertTrue(written["cost"]["overall"]["followup_reads_observed"] is False)
            finally:
                os.chdir(previous)


if __name__ == "__main__":
    unittest.main()
