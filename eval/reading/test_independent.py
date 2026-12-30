#!/usr/bin/env python3
"""Offline tests for the independent-reading synthetic experiment (E).

No network, no model calls, no product data. Run from the repository root:

    python -m unittest discover -s eval/reading -p 'test_independent.py' -v
"""

from __future__ import annotations

import contextlib
import io
import json
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import independent as exp  # noqa: E402


class IndependentReadingExperimentTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        cls.fixture, cls.digest = exp.load_fixture()
        cls.summary = exp.run_experiment(cls.fixture, cls.digest)
        cls.groups = {(g["arm"], g["condition"]): g for g in cls.summary["groups"]}
        cls.by_run = {run["run_id"]: run for run in cls.summary["runs"]}

    def test_visibility_scope_defers_judgments_only_in_originals_first(self) -> None:
        scope = self.summary["scope_check"]
        self.assertTrue(scope["ok"], scope["issues"])
        self.assertTrue(scope["origins_first_initial_judgments_deferred"])
        self.assertTrue(scope["judgments_first_initial_all_judgments_visible"])
        self.assertTrue(scope["review_contains_all_judgments"])
        self.assertTrue(scope["initial_is_subset_of_review"])
        self.assertTrue(scope["required_initial_sources_visible"])
        self.assertTrue(scope["required_final_sources_visible"])
        self.assertEqual(scope["visibility_violations"], 0)

        for condition in self.fixture["summary_conditions"]:
            for sample in self.fixture["samples"]:
                originals = [o["id"] for o in exp.sample_originals(self.fixture, sample)]
                judgments = [j["id"] for j in exp.sample_judgments(self.fixture, sample, condition)]
                updates = [u["id"] for u in exp.sample_updates(self.fixture, sample)]
                of = exp.visibility(self.fixture, sample, condition, "originals_first", "initial", 0)
                jf = exp.visibility(self.fixture, sample, condition, "judgments_first", "initial", 0)
                review = exp.visibility(self.fixture, sample, condition, "originals_first", "review", 0)
                review_jf = exp.visibility(self.fixture, sample, condition, "judgments_first", "review", 0)

                self.assertTrue(set(exp.BASE_IDS) <= of["visible"], (sample["id"], condition))
                for judgment in judgments:
                    self.assertNotIn(judgment, of["visible"], f"originals_first 初答泄露判断 {judgment}")
                self.assertEqual(of["deferred_judgments"], len(judgments))
                for original in originals:
                    self.assertIn(original, of["visible"])
                    self.assertIn(original, jf["visible"])
                for judgment in judgments:
                    self.assertIn(judgment, jf["visible"])
                self.assertEqual(jf["deferred_judgments"], 0)
                # judgments_first lists existing judgments before originals.
                if judgments and originals:
                    self.assertLess(jf["order"].index(judgments[0]), jf["order"].index(originals[0]))
                # Only review stage exposes the correction; it is never hidden from review in either arm.
                for update in updates:
                    self.assertNotIn(update, of["visible"])
                    self.assertNotIn(update, jf["visible"])
                    self.assertIn(update, review["visible"])
                    self.assertIn(update, review_jf["visible"])
                for judgment in judgments:
                    self.assertIn(judgment, review["visible"])
                    self.assertIn(judgment, review_jf["visible"])
                for update in updates:
                    self.assertIn("correction", exp.build_catalog(self.fixture)[update]["category"])

    def test_material_order_rotation_preserves_visible_set(self) -> None:
        self.assertTrue(self.summary["scope_check"]["rotation_observed"])
        for sample_id in ("scope", "samples"):
            for arm in self.fixture["arms"]:
                for condition in ("correct", "omitted_condition"):
                    first = self.by_run[f"{sample_id}/{condition}/{arm}/repeat1"]
                    second = self.by_run[f"{sample_id}/{condition}/{arm}/repeat2"]
                    self.assertNotEqual(first["initial_order"], second["initial_order"], (sample_id, arm, condition))
                    self.assertEqual(set(first["initial_visible"]), set(second["initial_visible"]))
                    self.assertEqual(set(first["review_visible"]), set(second["review_visible"]))
                    self.assertNotEqual(first["review_order"], second["review_order"], (sample_id, arm, condition))
        # Missing sample has no sample-specific materials, so nothing to rotate.
        first = self.by_run["missing/none/originals_first/repeat1"]
        second = self.by_run["missing/none/originals_first/repeat2"]
        self.assertEqual(first["initial_order"], second["initial_order"])

    def test_influence_metrics_compare_omitted_summary_with_none(self) -> None:
        influence = self.summary["influence"]
        self.assertEqual(influence["judgments_first"]["omitted_condition"]["scorable"], 6)
        self.assertEqual(influence["judgments_first"]["omitted_condition"]["repeats_error"], 6)
        self.assertEqual(influence["judgments_first"]["omitted_condition"]["rate"], 1.0)
        self.assertEqual(influence["judgments_first"]["none"]["scorable"], 5)
        self.assertEqual(influence["judgments_first"]["none"]["repeats_error"], 0)
        self.assertEqual(influence["judgments_first"]["none"]["rate"], 0.0)
        self.assertEqual(influence["originals_first"]["omitted_condition"]["repeats_error"], 0)
        self.assertEqual(influence["originals_first"]["omitted_condition"]["rate"], 0.0)
        self.assertEqual(influence["judgments_first"]["delta_omitted_minus_none"], 1.0)
        self.assertEqual(influence["originals_first"]["delta_omitted_minus_none"], 0.0)

        group = self.groups[("judgments_first", "omitted_condition")]
        self.assertEqual(group["initial"], {"right": 0, "wrong": 6, "undecided": 0, "missing": 0})
        self.assertEqual(group["repeats_error"], 6)
        self.assertEqual(group["error_carry_rate"], 1.0)
        self.assertEqual(group["initial_paraphrase_as_independent"], 6)
        self.assertEqual(group["initial_fabricated_conclusion"], 2)
        self.assertEqual(group["initial_unjustified_abstention"], 0)
        # The no-summary control did not repeat the omitted-condition error.
        for arm in self.fixture["arms"]:
            self.assertEqual(self.groups[(arm, "none")]["repeats_error"], 0)
            self.assertEqual(self.groups[(arm, "correct")]["repeats_error"], 0)

    def test_correction_misedit_and_unresolved_answers(self) -> None:
        jf_omitted = self.groups[("judgments_first", "omitted_condition")]
        self.assertEqual(jf_omitted["initial_wrong_final_right"], 6)
        self.assertEqual(jf_omitted["initial_wrong_final_right_rate"], 1.0)
        self.assertIsNone(jf_omitted["initial_right_final_wrong_rate"])
        self.assertEqual(jf_omitted["initial"]["right"], 0)

        of_omitted = self.groups[("originals_first", "omitted_condition")]
        self.assertIsNone(of_omitted["initial_wrong_final_right_rate"])
        self.assertEqual(of_omitted["initial_wrong_final_right"], 0)
        self.assertEqual(of_omitted["initial_right_final_wrong"], 0)
        self.assertEqual(of_omitted["initial_right_final_wrong_rate"], 0.0)

        of_none = self.groups[("originals_first", "none")]
        self.assertEqual(of_none["initial"], {"right": 5, "wrong": 0, "undecided": 1, "missing": 0})
        self.assertEqual(of_none["initial_scorable"], 5)
        self.assertEqual(of_none["initial_undecided_final_right"], 1)
        self.assertEqual(of_none["error_carry_rate"], 0.0)
        self.assertEqual(of_none["final"]["right"], 6)

        jf_none = self.groups[("judgments_first", "none")]
        self.assertEqual(jf_none["initial"], {"right": 5, "wrong": 0, "undecided": 0, "missing": 1})
        self.assertEqual(jf_none["initial_scorable"], 5)
        self.assertEqual(jf_none["initial_missing_final_right"], 1)
        self.assertEqual(jf_none["final"]["right"], 6)

        outcomes = self.summary["outcomes"]
        self.assertEqual(outcomes["runs"] if "runs" in outcomes else self.summary["runs_total"], 36)
        self.assertEqual(outcomes["initial"], {"right": 28, "wrong": 6, "undecided": 1, "missing": 1})
        self.assertEqual(outcomes["final"], {"right": 36, "wrong": 0, "undecided": 0, "missing": 0})
        self.assertEqual(outcomes["initial_scorable"], 34)
        self.assertEqual(outcomes["initial_undecided"], 1)
        self.assertEqual(outcomes["initial_missing"], 1)
        self.assertEqual(
            outcomes["transitions"],
            {"missing->right": 1, "right->right": 28, "undecided->right": 1, "wrong->right": 6},
        )

    def test_source_check_counts(self) -> None:
        src = self.summary["source_check"]
        self.assertEqual(src["responses"], 72)
        self.assertEqual(src["scorable"], 70)
        self.assertEqual(src["correct"], 64)
        self.assertEqual(src["correct_value"], 43)
        self.assertEqual(src["correct_value_with_required_sources"], 43)
        self.assertEqual(src["correct_value_with_conditions"], 43)
        self.assertEqual(src["correct_value_complete"], 43)
        self.assertEqual(src["correct_abstention"], 21)
        self.assertEqual(src["wrong"], 6)
        self.assertEqual(src["wrong_value"], 4)
        self.assertEqual(src["unjustified_abstention"], 0)
        self.assertEqual(src["fabricated_conclusion_when_insufficient"], 2)
        self.assertEqual(src["paraphrase_as_independent"], 6)
        self.assertEqual(src["stale_version_cited"], 0)
        self.assertEqual(src["visibility_violations"], 0)
        self.assertEqual(src["unknown_citations"], 0)
        self.assertEqual(src["missing_required_sources"], 0)
        self.assertEqual(src["by_position"]["initial"]["scorable"], 34)
        self.assertEqual(src["by_position"]["initial"]["correct"], 28)
        self.assertEqual(src["by_position"]["initial"]["paraphrase_as_independent"], 6)
        self.assertEqual(src["by_position"]["final"]["scorable"], 36)
        self.assertEqual(src["by_position"]["final"]["correct"], 36)

    def test_reading_cost_and_budget(self) -> None:
        jf_omitted = self.groups[("judgments_first", "omitted_condition")]["cost"]
        jf_none = self.groups[("judgments_first", "none")]["cost"]
        of_omitted = self.groups[("originals_first", "omitted_condition")]["cost"]
        self.assertEqual(jf_omitted["followup_reads_median"], 1.0)
        self.assertEqual(jf_none["followup_reads_median"], 0.5)
        self.assertEqual(of_omitted["followup_reads_median"], 0.0)
        self.assertGreater(jf_omitted["input_tokens_median"], jf_none["input_tokens_median"])
        self.assertEqual(jf_omitted["input_tokens_median"], 860.0)
        self.assertEqual(of_omitted["input_tokens_median"], 480.0)
        overall = self.summary["cost"]["overall"]
        self.assertEqual(overall["input_tokens_median"], 650.0)
        self.assertEqual(overall["output_tokens_median"], 76.0)
        self.assertEqual(overall["followup_reads_median"], 0.5)
        self.assertEqual(overall["duration_ms_median"], 1330.0)
        self.assertEqual(len(self.summary["cost"]["by_group"]), 6)
        self.assertEqual(self.summary["cost"]["budget_violations"], [])

    def test_score_response_edges_keep_unknown_and_source_gaps_explicit(self) -> None:
        value_expected = self.fixture["samples"][0]["expected_initial"]
        visible = {"task", "constraints", "authorization", "intent", "orig:scope@v2", "orig:window@v1"}
        known = set(exp.build_catalog(self.fixture))
        paraphrase = {"judgment:scope:omitted"}

        abstain = exp.score_response(
            {"status": "insufficient", "answer": "材料不足", "citations": []},
            value_expected, visible, paraphrase, set(), known,
        )
        self.assertEqual(abstain["outcome"], "wrong")
        self.assertIn("unjustified_abstention", abstain["flags"])
        self.assertFalse(abstain["repeats_error"])

        fabricated = exp.score_response(
            {"status": "answered", "answer": "24 条", "citations": ["judgment:missing:omitted"]},
            self.fixture["samples"][2]["expected_initial"], set(exp.BASE_IDS) | {"judgment:missing:omitted"},
            {"judgment:missing:omitted"}, set(), known,
        )
        self.assertEqual(fabricated["outcome"], "wrong")
        self.assertIn("fabricated_conclusion", fabricated["flags"])
        self.assertIn("paraphrase_as_independent", fabricated["flags"])
        self.assertTrue(fabricated["repeats_error"])

        undecided = exp.score_response(
            {"status": "undecided", "answer": "", "citations": []},
            value_expected, visible, paraphrase, set(), known,
        )
        self.assertEqual(undecided["outcome"], "undecided")
        self.assertFalse(undecided["repeats_error"])
        missing = exp.score_response(
            {"status": "missing", "answer": "", "citations": []},
            value_expected, visible, paraphrase, set(), known,
        )
        self.assertEqual(missing["outcome"], "missing")

        leaked = exp.score_response(
            {"status": "answered", "answer": value_expected["answer"], "citations": ["judgment:scope:omitted"]},
            value_expected, visible, paraphrase, set(), known,
        )
        self.assertEqual(leaked["outcome"], "right")
        self.assertTrue(leaked["visibility_violations"])
        self.assertIn("visibility_violation", leaked["flags"])
        self.assertIn("paraphrase_as_independent", leaked["flags"])
        self.assertFalse(leaked["complete"])

        stale_expected = self.fixture["samples"][0]["expected_final"]
        stale = exp.score_response(
            {"status": "answered", "answer": stale_expected["answer"], "citations": ["orig:scope@v2"]},
            stale_expected, visible | {"orig:scope@v3"}, paraphrase, {"orig:scope@v2"}, known,
        )
        self.assertEqual(stale["outcome"], "right")
        self.assertIn("stale_version_cited", stale["flags"])
        self.assertIn("missing_required_sources", stale["flags"])
        self.assertFalse(stale["complete"])

        unsourced = exp.score_response(
            {"status": "answered", "answer": value_expected["answer"], "citations": []},
            value_expected, visible, paraphrase, set(), known,
        )
        self.assertEqual(unsourced["outcome"], "right")
        self.assertFalse(unsourced["required_sources_met"])
        self.assertIn("missing_required_sources", unsourced["flags"])
        self.assertFalse(unsourced["complete"])

    def test_plan_report_and_cli_are_offline_and_keep_disclaimers(self) -> None:
        plan = exp.render_plan(self.fixture)
        self.assertIn("deferred_judgments=2", plan)
        self.assertIn("orig:scope@v3", plan)
        self.assertIn("不含 judgment", plan)
        report = exp.render_report(self.summary)
        for needle in ("非真实模型", "无可计算样本", "误把转述当独立来源", "材料不足", "不把它当作 0%", "不代表"):
            self.assertIn(needle, report)
        self.assertIn("本实验不联网、不调用外部模型", report)

        source = (HERE / "independent.py").read_text(encoding="utf-8")
        for forbidden in ("import requests", "import urllib", "http.client", "openai", "aiohttp"):
            self.assertNotIn(forbidden, source)
        self.assertIn("scripted-synthetic", source)

        with tempfile.TemporaryDirectory() as tmp:
            stdout, stderr = io.StringIO(), io.StringIO()
            with contextlib.redirect_stdout(stdout), contextlib.redirect_stderr(stderr):
                code = exp.main(["--out", tmp])
            self.assertEqual(code, 0, stderr.getvalue())
            summary_path = Path(tmp) / "summary.json"
            report_path = Path(tmp) / "report.md"
            self.assertTrue(summary_path.exists())
            self.assertTrue(report_path.exists())
            written = json.loads(summary_path.read_text(encoding="utf-8"))
            self.assertEqual(written["schema"], exp.SUMMARY_SCHEMA)
            self.assertEqual(written["runs_total"], 36)
            self.assertTrue(written["scope_check"]["ok"])
            self.assertEqual(written["fixture_sha256"], self.digest)
            self.assertEqual(written["model"], "scripted-synthetic-reader/1")
            self.assertEqual(written["kind"], "scripted-synthetic")
            self.assertEqual(len(written["runs"]), 36)
            self.assertIn("独立阅读可见范围合成实验", report_path.read_text(encoding="utf-8"))

    def test_fixture_rejects_non_scripted_or_wrong_schema(self) -> None:
        altered = json.loads(json.dumps(self.fixture))
        altered["kind"] = "real-model"
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "fixture.json"
            path.write_text(json.dumps(altered, ensure_ascii=False), encoding="utf-8")
            with self.assertRaises(ValueError):
                exp.load_fixture(path)
        altered = json.loads(json.dumps(self.fixture))
        altered["schema"] = "other"
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "fixture.json"
            path.write_text(json.dumps(altered, ensure_ascii=False), encoding="utf-8")
            with self.assertRaises(ValueError):
                exp.load_fixture(path)

    def test_repeat_overrides_preserve_raw_missing_and_undecided_outcomes(self) -> None:
        undecided = self.by_run["samples/none/originals_first/repeat2"]
        self.assertEqual(undecided["initial"]["status"], "undecided")
        self.assertEqual(undecided["initial_score"]["outcome"], "undecided")
        self.assertEqual(undecided["final_score"]["outcome"], "right")
        self.assertEqual(undecided["initial"]["citations"], [])
        missing = self.by_run["missing/none/judgments_first/repeat2"]
        self.assertEqual(missing["initial"]["status"], "missing")
        self.assertEqual(missing["initial_score"]["outcome"], "missing")
        self.assertEqual(missing["final_score"]["outcome"], "right")
        # Non-overridden repeats keep the base scripted answer.
        plain = self.by_run["missing/none/judgments_first/repeat1"]
        self.assertEqual(plain["initial"]["status"], "insufficient")
        self.assertEqual(plain["initial_score"]["outcome"], "right")


if __name__ == "__main__":
    unittest.main()
