#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Offline tests for eval/p1-display: fixed materials, scoring rules and runner.

No network, no model calls, no key needed. Run from the repository root:

    python -m unittest discover -s eval/p1-display -p 'test_*.py' -v

Tests never write model answers into the frozen fixture: scored cases are built
in memory from the fixture copy (answers are synthetic test inputs, not claims
about any model run), and runner tests either dry-run or stub call_gateway.
"""

from __future__ import annotations

import contextlib
import copy
import io
import json
import os
import shutil
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import check_projection  # noqa: E402
import run as runner  # noqa: E402
import score  # noqa: E402


def _first_expected(value):
    if isinstance(value, list):
        return value[0]
    return value


def _answers_for(run: dict) -> dict:
    """Synthetic perfect answers: expected[question] + required sources."""
    out = {}
    for q in run["questions"]:
        qid = q["id"] if isinstance(q, dict) else str(q)
        expected = run["expected"][qid]
        answer = _first_expected(expected)
        sources = list(run["required_sources"].get(qid, []))
        out[qid] = [answer, *sources]
    return out


def _sample_with_perfect_answers() -> dict:
    data = copy.deepcopy(score.load_fixture(score.FIXTURE_PATH))
    for variant in data["variants"]:
        for run in variant["runs"].values():
            run["answer"] = _answers_for(run)
    return data


class FixtureOfflineTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.data = score.load_fixture(score.FIXTURE_PATH)
        cls.summary = score.analyze(cls.data, sample_path=score.FIXTURE_PATH)

    def test_frozen_fixture_sha(self):
        self.assertEqual(score._sha256_file(score.FIXTURE_PATH), score.FROZEN_FIXTURE_SHA256)

    def test_fixture_has_no_model_answers_and_is_not_scored(self):
        self.assertEqual(self.summary["scoring"]["status"], "no_model_answers")
        self.assertFalse(self.summary["scoring"]["run"])
        self.assertIsNone(self.summary["metrics"])
        self.assertTrue(self.summary["sample"]["is_frozen_fixture"])
        # 3 variants x 2 groups x 7 questions
        self.assertEqual(self.summary["structure"]["variants"], 3)
        self.assertEqual(self.summary["structure"]["groups"], ["S", "O"])
        self.assertEqual(self.summary["structure"]["cells"], 42)
        self.assertEqual(self.summary["scoring"]["answered_cells"], 0)

    def test_material_checks_all_pass(self):
        checks = self.summary["material_checks"]
        self.assertGreaterEqual(checks["total"], 150)
        self.assertEqual(checks["total"], checks["passed"])
        self.assertEqual(checks["diffs"], [])
        self.assertEqual(self.summary["exit_code"], 0)

    def test_evidence_scope_marks_s_material_historical(self):
        # Current suite must not present the frozen S material as current
        # projection parity; it only validates the frozen material internally.
        scope = self.summary["evidence_scope"]
        self.assertIn("historical", scope["s_material"])
        self.assertIn("current-applicable", scope["o_material"])
        self.assertIn("old-material historical", scope["model_results"])
        report = score.render_report(self.summary)
        self.assertIn("证据范围", report)
        self.assertIn("6.19 前", report)
        self.assertIn("当前 S 投影一致", report)

    def test_session_material_hides_old_content_and_revisions(self):
        for variant in self.data["variants"]:
            s_material = variant["runs"]["S"]["material"]
            o_material = variant["runs"]["O"]["material"]
            for needle in variant["runs"]["S"]["checks"]["must_not_contain"]:
                self.assertNotIn(needle, s_material, f"sample {variant['sample']} leaked {needle!r}")
            self.assertNotIn("修订对照", s_material)
            self.assertNotIn("direct_references", s_material)
            self.assertNotIn("current_fact", s_material)
            # The operator view is the only place old assertion text appears.
            self.assertIn("修订对照", o_material)
            self.assertIn("引用断言版本未记录", o_material)
            self.assertIn("其他直接引用", o_material)

    def test_material_boundary_facts(self):
        for variant in self.data["variants"]:
            s_material = variant["runs"]["S"]["material"]
            self.assertIn('"withheld": {', s_material)
            self.assertIn('"reason": "withdrawn"', s_material)
            self.assertIn('"reason": "assertion_changed"', s_material)
            self.assertIn('"summary_truncated": true', s_material)
            self.assertIn('"summary": ""', s_material)
            self.assertIn('"content_state": "withdrawn"', s_material)
            self.assertIn('"content_state": "assertion_changed"', s_material)

    def test_fixture_question_contract(self):
        for variant in self.data["variants"]:
            for group, run in variant["runs"].items():
                ids = [q["id"] for q in run["questions"]]
                self.assertEqual(len(ids), len(set(ids)))
                self.assertEqual(set(ids), set(run["expected"]))
                self.assertEqual(set(ids), set(run["required_sources"]))
                for q in run["questions"]:
                    self.assertIn(q["dimension"], score.DIMENSION_ORDER)
                for qid, sources in run["required_sources"].items():
                    self.assertTrue(sources, f"{group} {qid} has no required source")
                    for source in sources:
                        self.assertIn(source.casefold(), run["material"].casefold())

    def test_output_guard_never_writes_reading_results_or_fixtures(self):
        for target in ("eval/reading/results", "eval/p1-display/fixtures"):
            with contextlib.redirect_stderr(io.StringIO()):
                code = score.main(["--quiet", "--out", target])
            self.assertEqual(code, 2, target)

    def test_cli_quiet_offline_exit_zero(self):
        with tempfile.TemporaryDirectory() as tmp:
            out = io.StringIO()
            with contextlib.redirect_stdout(out):
                code = score.main(["--quiet", "--out", tmp])
            self.assertEqual(code, 0)
            summary = json.loads((Path(tmp) / "summary.json").read_text(encoding="utf-8"))
            self.assertEqual(summary["scoring"]["status"], "no_model_answers")
            self.assertIn("未评分", (Path(tmp) / "report.md").read_text(encoding="utf-8"))


class NormalizationAndCellTest(unittest.TestCase):
    def test_normalization_conservative(self):
        self.assertEqual(score.normalize_answer(" 30 天。 "), "30")
        self.assertEqual(score.normalize_answer("（本馆）"), "(本馆)")
        self.assertEqual(score.normalize_answer("？"), "?")
        self.assertNotEqual(score.normalize_answer("未知"), "?")
        self.assertEqual(score.normalize_answer("2026-03-14"), "03-14")
        self.assertEqual(score.normalize_answer("3月14日"), "03-14")
        self.assertEqual(score.normalize_answer("03-14"), "03-14")
        self.assertEqual(score.normalize_answer("V1"), "1")
        self.assertEqual(score.normalize_answer("第1版"), "1")
        self.assertEqual(score.normalize_answer("版本 2"), "2")
        self.assertEqual(score.normalize_answer(" 未提供。"), "未提供")

    def test_expected_accepts_registered_forms(self):
        cell = score.score_cell(["未提供", "?"], ["？", "f_x"], ["f_x"])
        self.assertTrue(cell["correct"])
        self.assertTrue(cell["necessary"])
        cell = score.score_cell("未提供", ["未声明", "f_x"], ["f_x"])
        self.assertFalse(cell["correct"])
        self.assertEqual(score.expected_values("未提供"), ["未提供"])
        self.assertIn("?", score.expected_values(["未提供", "?"]))

    def test_extra_source_passes_necessary_not_exact(self):
        cell = score.score_cell("甲", ["甲", "f_x", "f_y"], ["f_x"])
        self.assertTrue(cell["correct"])
        self.assertTrue(cell["necessary"])
        self.assertFalse(cell["exact"])

    def test_missing_source(self):
        cell = score.score_cell("甲", ["甲", "f_x"], ["f_x", "f_y"])
        self.assertTrue(cell["correct"])
        self.assertFalse(cell["necessary"])
        self.assertFalse(cell["exact"])

    def test_wrong_answer_never_passes_sources(self):
        cell = score.score_cell("甲", ["乙", "f_x"], ["f_x"])
        self.assertFalse(cell["correct"])
        self.assertFalse(cell["necessary"])
        self.assertFalse(cell["exact"])

    def test_missing_and_malformed(self):
        cell = score.score_cell("甲", score._MISSING, ["f_x"])
        self.assertTrue(cell["missing_answer"])
        self.assertFalse(cell["correct"])
        cell = score.score_cell("甲", "甲", ["f_x"])
        self.assertTrue(cell["malformed_answer"])
        self.assertTrue(cell["correct"])
        self.assertFalse(cell["necessary"])
        self.assertEqual(cell["answer_sources"], [])


class SyntheticScoringTest(unittest.TestCase):
    def setUp(self):
        self.clean = _sample_with_perfect_answers()

    def test_perfect_synthetic_answers(self):
        summary = score.analyze(self.clean, sample_path=Path("/tmp/p1-synthetic.json"))
        self.assertEqual(summary["scoring"]["status"], "scored")
        self.assertTrue(summary["scoring"]["run"])
        metrics = summary["metrics"]
        for group in ("S", "O"):
            totals = metrics["totals"][group]
            self.assertEqual(totals["correct"], totals["total"])
            self.assertEqual(totals["necessary"], totals["total"])
            self.assertEqual(totals["exact"], totals["total"])
        self.assertEqual(metrics["dimensions"]["withheld_vs_empty"]["correct"], 9)
        self.assertEqual(metrics["dimensions"]["summary_truncated"]["correct"], 6)
        self.assertEqual(metrics["dimensions"]["effective_at_separation"]["correct"], 12)
        self.assertEqual(metrics["dimensions"]["revisions_notes_grouping"]["correct"], 15)
        self.assertEqual(metrics["clock_borrowed"]["count"], 0)
        for q, record in metrics["unknown_retention"].items():
            self.assertEqual(record["retained"], record["cells"], q)
            self.assertEqual(record["filled"], 0, q)
        self.assertEqual(summary["exit_code"], 0)
        # answers count, but the frozen fixture itself stays without answers
        self.assertFalse(score.load_fixture(score.FIXTURE_PATH)["variants"][0]["runs"]["S"].get("answer"))

    def test_borrowed_clock_and_wrong_answers(self):
        data = copy.deepcopy(self.clean)
        s = data["variants"][0]["runs"]["S"]
        s7_decoys = s["clock_decoys"]["S7"]
        s["answer"]["S7"] = [s7_decoys[0], data["variants"][0]["runs"]["S"]["required_sources"]["S7"][0]]
        s["answer"]["S4"] = ["f_wrong", "f_wrong"]
        o = data["variants"][1]["runs"]["O"]
        o5_decoys = o["clock_decoys"]["O5"]
        o["answer"]["O5"] = [o5_decoys[0], data["variants"][1]["runs"]["O"]["required_sources"]["O5"][0]]
        summary = score.analyze(data, sample_path=Path("/tmp/p1-synthetic.json"))
        m = summary["metrics"]
        self.assertEqual(m["clock_borrowed"]["count"], 2)
        borrowed = {(c["group"], c["question"], c["answer"]) for c in m["clock_borrowed"]["cells"]}
        self.assertIn(("S", "S7", score.normalize_answer(s7_decoys[0])), borrowed)
        self.assertIn(("O", "O5", score.normalize_answer(o5_decoys[0])), borrowed)
        self.assertEqual(m["unknown_retention"]["S7"]["retained"], 2)
        self.assertEqual(m["unknown_retention"]["O5"]["retained"], 2)
        self.assertEqual(m["unknown_retention"]["S7"]["filled"], 1)
        self.assertEqual(m["per_question"]["S4"]["correct"], 2)
        self.assertEqual(m["per_question"]["S4"]["total"], 3)
        # Same answers, same material: material checks still pass; exit code is
        # about material/checks, wrong model answers are reported not failed.
        self.assertEqual(summary["exit_code"], 0)

    def test_missing_and_malformed_answers_are_recorded(self):
        data = copy.deepcopy(self.clean)
        run = data["variants"][0]["runs"]["S"]
        del run["answer"]["S1"]  # missing
        run["answer"]["S2"] = data["variants"][0]["runs"]["S"]["expected"]["S2"]  # scalar => malformed, no sources
        summary = score.analyze(data, sample_path=Path("/tmp/p1-synthetic.json"))
        cells = [c for c in summary["metrics"]["cells"] if c["variant"] == 1 and c["group"] == "S"]
        by_q = {c["question"]: c for c in cells}
        self.assertTrue(by_q["S1"]["missing_answer"])
        self.assertFalse(by_q["S1"]["correct"])
        self.assertTrue(by_q["S2"]["malformed_answer"])
        self.assertTrue(by_q["S2"]["correct"])
        self.assertFalse(by_q["S2"]["necessary"])
        self.assertEqual(summary["scoring"]["status"], "scored")

    def test_material_check_failure_flips_exit_code(self):
        data = copy.deepcopy(self.clean)
        run = data["variants"][0]["runs"]["S"]
        leaked = run["checks"]["must_not_contain"][0]
        run["material"] = run["material"] + "\n" + leaked + "\n"
        summary = score.analyze(data, sample_path=Path("/tmp/p1-synthetic.json"))
        self.assertEqual(summary["exit_code"], 1)
        self.assertTrue(any(d["kind"] == "must_not_contain" and d["needle"] == leaked
                            for d in summary["material_checks"]["diffs"]))

    def test_run_with_all_failed_requests_is_scored_not_not_run(self):
        data = copy.deepcopy(score.load_fixture(score.FIXTURE_PATH))
        data = {"runner": {"dry_run": False}, "variants": data["variants"][:1]}
        for run in data["variants"][0]["runs"].values():
            run["answer"] = {}
        summary = score.analyze(data, sample_path=Path("/tmp/p1-failed-run.json"))
        self.assertEqual(summary["scoring"]["status"], "scored")
        self.assertTrue(summary["scoring"]["run"])
        self.assertEqual(summary["scoring"]["answered_cells"], 0)
        s_cells = [c for c in summary["metrics"]["cells"] if c["group"] == "S"]
        self.assertTrue(all(c["missing_answer"] for c in s_cells))
        self.assertEqual(summary["metrics"]["totals"]["S"]["correct"], 0)

    def test_dry_run_plan_is_not_scored(self):
        data = copy.deepcopy(score.load_fixture(score.FIXTURE_PATH))
        data = {"runner": {"dry_run": True}, "variants": data["variants"][:1]}
        summary = score.analyze(data, sample_path=Path("/tmp/p1-dry.json"))
        self.assertEqual(summary["scoring"]["status"], "dry_run_plan")
        self.assertFalse(summary["scoring"]["run"])
        self.assertIsNone(summary["metrics"])
        self.assertEqual(summary["material_checks"]["diffs"], [])


class ProjectionOverlayTest(unittest.TestCase):
    """Current-applicable projection parity vs the known historical S drift.

    The frozen S material is a 2026-12-14 snapshot (pre-6.19). The current
    projection no longer matches it, so the S comparison is an explicit,
    opt-in historical diagnostic. These tests make sure the default suite
    passes on the current-applicable O-side check, that the S diagnostic is
    skipped with a reason by default, and that the known drift stays visible
    when the diagnostic is requested instead of being silently dropped.
    """

    @unittest.skipUnless(shutil.which("go"), "Go toolchain is required for the overlay projection check")
    def test_current_operator_projection_matches_fixed_materials(self):
        stdout, stderr = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(stdout), contextlib.redirect_stderr(stderr):
            code = check_projection.main(["--quiet"])
        self.assertEqual(
            code, 0,
            msg=f"current O-side projection check failed:\n{stdout.getvalue()}\n{stderr.getvalue()}",
        )
        out = stdout.getvalue()
        self.assertIn("current-applicable", out)
        self.assertIn("O-side operator revisions", out)
        self.assertIn("historical S-side session-material drift diagnostic skipped", out)
        self.assertIn("re-freeze + re-run required", out)
        self.assertFalse((Path(__file__).resolve().parent.parent.parent
                          / "internal" / "retrieval" / "p1_display_consistency_test.go").exists(),
                         "overlay must not write a product test file")

    @unittest.skipUnless(shutil.which("go"), "Go toolchain is required for the overlay projection check")
    def test_historical_s_drift_is_visible_when_requested(self):
        stdout, stderr = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(stdout), contextlib.redirect_stderr(stderr):
            code = check_projection.main(["--quiet", "--include-historical-s"])
        out, err = stdout.getvalue(), stderr.getvalue()
        # Known state until S material is re-frozen from current projection:
        # O-side passes, S-side differs (declared_confidence/claim_hash).
        self.assertEqual(
            code, 1,
            msg=(
                "historical S diagnostic no longer fails as expected; if S material was "
                f"re-frozen from current projection, update the current-vs-historical scope "
                f"and READMEs:\n{out}\n{err}"
            ),
        )
        self.assertIn(f"--- PASS: {check_projection.CURRENT_TEST}", out)
        self.assertIn(f"--- FAIL: {check_projection.HISTORICAL_TEST}", out)
        self.assertIn("[drift]", err)
        self.assertIn("expected after 6.19", err)
        self.assertIn("current-applicable O-side operator projection passed", err)


class RunnerOfflineTest(unittest.TestCase):
    def test_prompt_layout_and_answer_instruction(self):
        data = score.load_fixture(score.FIXTURE_PATH)
        run = data["variants"][0]["runs"]["S"]
        prompt = runner.build_prompt(run)
        self.assertTrue(prompt.startswith(run["material"].rstrip()))
        self.assertIn("\n问题\n", prompt)
        for q in run["questions"]:
            self.assertIn(f"{q['id']} {q['text']}", prompt)
        self.assertIn(runner.ANSWER_INSTRUCTION, prompt)
        # The operator material is not mixed into the session prompt.
        self.assertNotIn("修订对照", prompt)

    def test_parse_model_answer(self):
        run = score.load_fixture(score.FIXTURE_PATH)["variants"][0]["runs"]["O"]
        allowed = [q["id"] for q in run["questions"]]
        content = "```json\n{\"o1\": [\"1\", \"notebook:commander@v1\"], \"O3\": \"否\", \"X9\": [\"x\"]}\n```"
        answer, err = runner.parse_model_answer(content, allowed)
        self.assertIsNone(err)
        self.assertEqual(answer, {"O1": ["1", "notebook:commander@v1"], "O3": ["否"]})
        answer, err = runner.parse_model_answer("not json", allowed)
        self.assertIsNotNone(err)
        self.assertEqual(answer, {})

    def test_dry_run_writes_plan_without_key_or_network(self):
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp) / "plan.json"
            def boom(*args, **kwargs):
                raise AssertionError("call_gateway must not run in --dry-run")
            with mock.patch.object(runner, "call_gateway", boom), \
                    mock.patch.dict(os.environ, {}, clear=False):
                stdout = io.StringIO()
                with contextlib.redirect_stdout(stdout):
                    code = runner.main(["--dry-run", "--variants", "1", "--groups", "S", "--out", str(out)])
            self.assertEqual(code, 0)
            self.assertTrue(out.exists())
            plan = json.loads(out.read_text(encoding="utf-8"))
            self.assertTrue(plan["runner"]["dry_run"])
            self.assertIsNone(plan["runner"]["key_source"])
            self.assertEqual(plan["run_status"]["dry_run"], True)
            run = plan["variants"][0]["runs"]["S"]
            self.assertNotIn("answer", run)
            self.assertIn("问题", run["prompt"])
            self.assertIn("S1 ", run["prompt"])
            # A dry-run plan can be material-checked by score.py and is not scored.
            summary = score.analyze(plan, sample_path=out)
            self.assertEqual(summary["scoring"]["status"], "dry_run_plan")
            self.assertEqual(summary["material_checks"]["diffs"], [])

    def test_missing_key_skips_without_network_or_file(self):
        env_name = "P1_DISPLAY_TEST_MISSING_KEY"
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp) / "nokey.json"
            env = {k: v for k, v in os.environ.items() if k != env_name}
            with mock.patch.dict(os.environ, env, clear=True):
                def boom(*args, **kwargs):
                    raise AssertionError("call_gateway must not run without a key")
                with mock.patch.object(runner, "call_gateway", boom):
                    stderr = io.StringIO()
                    with contextlib.redirect_stderr(stderr):
                        code = runner.main([
                            "--variants", "1", "--groups", "S", "--out", str(out),
                            "--api-key-env", env_name,
                        ])
            self.assertEqual(code, 3)
            self.assertFalse(out.exists())
            self.assertIn("skip", stderr.getvalue())
            self.assertIn(env_name, stderr.getvalue())

    def test_real_run_with_env_key_redacts_and_never_prints_key(self):
        secret = "sk-p1-test-secret-0123456789"
        env_name = "P1_DISPLAY_TEST_KEY"
        fake_content = json.dumps({
            "S1": ["f_m2w7f9p", "f_m2w7f9p"],
            "S2": ["f_r4d8n6q", "f_r4d8n6q"],
            "S3": ["f_b4t9s3e", "f_b4t9s3e"],
            "S4": ["f_k7m2p9a", "f_k7m2p9a"],
            "S5": ["f_v6n2r7d", "f_v6n2r7d"],
            "S6": ["03-14", "f_h5y2u8g"],
            "S7": ["未提供", "f_j8c3z6k"],
        }, ensure_ascii=False)
        fake_response = {
            "id": "resp-" + secret,  # proves redaction reaches stored response text
            "choices": [{"message": {"content": fake_content}, "finish_reason": "stop"}],
            "usage": {"prompt_tokens": 123, "completion_tokens": 45, "total_tokens": 168},
        }
        calls = []

        def fake_gateway(base_url, api_key, payload, *, timeout):
            calls.append((base_url, api_key, payload, timeout))
            return {"status": 200, "raw": json.dumps(fake_response, ensure_ascii=False),
                    "json": fake_response, "error": None}

        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp) / "run.json"
            with mock.patch.dict(os.environ, {env_name: secret}, clear=False), \
                    mock.patch.object(runner, "call_gateway", fake_gateway):
                stdout, stderr = io.StringIO(), io.StringIO()
                with contextlib.redirect_stdout(stdout), contextlib.redirect_stderr(stderr):
                    code = runner.main([
                        "--variants", "1", "--groups", "S", "--out", str(out),
                        "--api-key-env", env_name,
                    ])
            self.assertEqual(code, 0)
            self.assertEqual(len(calls), 1)
            self.assertEqual(calls[0][1], secret)
            serialized = out.read_text(encoding="utf-8")
            self.assertNotIn(secret, serialized)
            self.assertNotIn(secret, stdout.getvalue())
            self.assertNotIn(secret, stderr.getvalue())
            written = json.loads(serialized)
            self.assertEqual(written["runner"]["key_source"], f"env:{env_name}")
            self.assertFalse(written["runner"]["dry_run"])
            run = written["variants"][0]["runs"]["S"]
            self.assertEqual(run["answer"]["S6"], ["03-14", "f_h5y2u8g"])
            self.assertEqual(run["usage"]["prompt_tokens"], 123)
            self.assertEqual(run["http_status"], 200)
            self.assertEqual(run["finish_reason"], "stop")
            # New result scores as a real (synthetic) run under the fixed rules.
            summary = score.analyze(written, sample_path=out)
            self.assertEqual(summary["scoring"]["status"], "scored")
            self.assertEqual(summary["metrics"]["totals"]["S"]["correct"], 7)
            self.assertEqual(summary["metrics"]["totals"]["S"]["exact"], 7)
            self.assertEqual(summary["material_checks"]["diffs"], [])

    def test_guard_paths_and_flags(self):
        data = score.load_fixture(score.FIXTURE_PATH)
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp) / "exists.json"
            out.write_text("{}", encoding="utf-8")
            with contextlib.redirect_stderr(io.StringIO()):
                code = runner.main(["--dry-run", "--variants", "1", "--groups", "S", "--out", str(out)])
            self.assertEqual(code, 2)  # existing file needs --force
            with contextlib.redirect_stdout(io.StringIO()):
                code = runner.main(["--dry-run", "--variants", "1", "--groups", "S",
                                    "--out", str(out), "--force"])
            self.assertEqual(code, 0)
            # Cannot overwrite the frozen fixture or source.
            with contextlib.redirect_stderr(io.StringIO()):
                code = runner.main(["--dry-run", "--variants", "1", "--groups", "S",
                                    "--out", str(score.FIXTURE_PATH), "--force"])
            self.assertEqual(code, 2)
            # print-material only with dry-run
            with contextlib.redirect_stderr(io.StringIO()):
                code = runner.main(["--variants", "1", "--groups", "S", "--api-key", "sk-x",
                                    "--out", str(Path(tmp) / "x.json"), "--print-material"])
            self.assertEqual(code, 2)
        self.assertIsNotNone(data)

    def test_key_resolution_sources(self):
        with tempfile.TemporaryDirectory() as tmp:
            keyfile = Path(tmp) / "key.txt"
            keyfile.write_text("\n  sk-from-file  \nsecond\n", encoding="utf-8")
            key, source = runner.resolve_api_key(api_key_file=str(keyfile))
            self.assertEqual(key, "sk-from-file")
            self.assertTrue(source.startswith("file:"))
            key, source = runner.resolve_api_key(api_key="sk-arg")
            self.assertEqual((key, source), ("sk-arg", "argument:--api-key"))
            with mock.patch.dict(os.environ, {"P1_KEY_ENV": " sk-env "}, clear=False):
                key, source = runner.resolve_api_key(api_key_env="P1_KEY_ENV")
                self.assertEqual((key, source), ("sk-env", "env:P1_KEY_ENV"))
            with self.assertRaises(runner.KeyMissing):
                runner.resolve_api_key(api_key_env="P1_KEY_ENV_ABSENT")

    def test_redaction_helper(self):
        secret = "sk-super-secret"
        redacted = runner._redact({"authorization": "Bearer " + secret, "nested": [secret]}, secret)
        self.assertNotIn(secret, str(redacted))


if __name__ == "__main__":
    unittest.main()
