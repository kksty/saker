"""Offline tests for eval/read-help/score.py.

Run: python -m unittest discover -s eval/read-help -p 'test_*.py' -v
No model, key, network or Saker binary is needed.
"""

from __future__ import annotations

import contextlib
import io
import json
import hashlib
import re
import tempfile
import unittest
from pathlib import Path

import score

HERE = Path(__file__).resolve().parent
FIXTURES = HERE / "fixtures"


def expected_spec() -> dict:
    return {
        "task_id": "demo",
        "question": "demo question",
        "answer_markers": ["OK"],
        "trace_markers": ["END"],
        "signals": [
            {"name": "answer_ok", "kind": "answer", "mode": "any", "patterns": ["OK"]},
            {"name": "trace_end", "kind": "trace", "mode": "all", "patterns": ["END"]},
            {"name": "claims_complete", "kind": "answer", "mode": "any", "patterns": ["完整", "读全"]},
            {"name": "empty_claim", "kind": "answer", "mode": "any", "patterns": ["为空", "空事实"]},
            {"name": "empty_negated", "kind": "answer", "mode": "any", "patterns": ["不是空", "不能当作空"]},
        ],
        "checks": [
            {"id": "answer", "description": "answer gives OK", "all_true": ["answer_ok"]},
            {"id": "trace", "description": "trace saw END", "all_true": ["trace_end"]},
        ],
        "misreads": [
            {
                "id": "claimed_complete_but_incomplete",
                "description": "claims complete without END",
                "all_true": ["claims_complete"],
                "any_false": ["trace_end"],
            },
            {
                "id": "treated_as_empty",
                "description": "called existing fact empty",
                "all_true": ["empty_claim"],
                "all_false": ["empty_negated", "answer_ok"],
            },
        ],
    }


def build_record(
    arm: str = "full",
    task: str = "demo",
    run: int = 1,
    *,
    answer: str = "OK",
    trace: str = "END",
    facts_trace: str | None = None,
    facts_desc: int | None = None,
    help_present: bool | None = None,
    tool_names: list[str] | None = None,
    help_calls: int = 0,
    bash_calls: int = 0,
    bash_visible: bool = False,
    skill_loaded: bool = True,
    request_count: int = 5,
    prompt_tokens: int = 1000,
    completion_tokens: int = 100,
    duration_ms: int = 1000,
    run_status: str = "done",
    run_id: str | None = None,
    expected: dict | None = None,
    multi_id: int = 0,
    doc_offset: int = 0,
    evidence_offset: int = 0,
    facts_paged: int = 0,
    upstream_errors: int = 0,
) -> dict:
    exp = expected if expected is not None else expected_spec()
    if facts_trace is None:
        facts_trace = trace
    if facts_desc is None:
        facts_desc = 2556 if arm == "full" else 1205
    if help_present is None:
        help_present = arm == "layered"
    if tool_names is None:
        tool_names = list(score.BASE_TOOLS)
        if arm == "layered":
            tool_names.append("saker_help")
    signals = score.eval_signals(exp["signals"], answer, facts_trace)
    checks = []
    failed = []
    for rule in exp["checks"]:
        ok, unmet = score.eval_rule(rule, signals)
        checks.append({"id": rule["id"], "description": rule["description"], "passed": ok, "unmet": unmet})
        if not ok:
            failed.append(rule["id"])
    misreads = []
    flagged = []
    for rule in exp["misreads"]:
        on, unmet = score.eval_rule(rule, signals)
        misreads.append({"id": rule["id"], "description": rule["description"], "flagged": on, "unmet": unmet})
        if on:
            flagged.append(rule["id"])
    answer_found, answer_missing = score.find_markers(exp["answer_markers"], answer)
    trace_found, trace_missing = score.find_markers(exp["trace_markers"], facts_trace)
    tool_names = sorted(tool_names)
    saker_tools = sorted(n for n in tool_names if n.startswith("saker_"))
    return {
        "schema": score.RUN_SCHEMA,
        "fake_model": True,
        "arm": arm,
        "task": task,
        "run": run,
        "run_id": run_id or f"run-{arm}-{task}-{run}",
        "run_status": run_status,
        "duration_ms": duration_ms,
        "request_count": request_count,
        "prompt_tokens": prompt_tokens,
        "completion_tokens": completion_tokens,
        "total_tokens": prompt_tokens + completion_tokens,
        "upstream_error_count": upstream_errors,
        "answer": answer,
        "trace_text": trace,
        "trace_bytes": len(trace),
        "facts_trace_text": facts_trace,
        "facts_trace_bytes": len(facts_trace),
        "tool_calls": {
            "total": 3,
            "saker_facts": 2,
            "saker_facts_paged": facts_paged,
            "saker_facts_plain": 2 - facts_paged if facts_paged <= 2 else 0,
            "saker_facts_multi_id": multi_id,
            "saker_facts_doc_offset": doc_offset,
            "saker_facts_evidence_offset": evidence_offset,
            "saker_help": help_calls,
            "saker_help_topics": ["facts"] if help_calls else [],
            "bash": bash_calls,
            "other": [],
            "by_tool": {"saker_facts": 2, "saker_help": help_calls},
        },
        "model_visible": {
            "tool_names": tool_names,
            "tool_count": len(tool_names),
            "saker_tools": saker_tools,
            "tool_defs_wire_bytes": 10000 if arm == "full" else 9200,
            "tool_descriptions_bytes": 9000 if arm == "full" else 8000,
            "facts_description_bytes": facts_desc,
            "help_tool_present": help_present,
            "help_description_bytes": 287 if help_present else 0,
            "bash_visible": bash_visible,
            "system_prompt_bytes": 5000,
            "collab_skill_loaded": skill_loaded,
        },
        "arm_contract": {"arm_ok": True},
        "skill_sha256": {"collaborate": "a" * 64, "commander": "b" * 64},
        "fixture": {},
        "markers": {
            "answer_expected": exp["answer_markers"],
            "answer_found": answer_found,
            "answer_missing": answer_missing,
            "trace_expected": exp["trace_markers"],
            "trace_found": trace_found,
            "trace_missing": trace_missing,
        },
        "signals": signals,
        "checks": checks,
        "misreads": misreads,
        "auto": {"correct": not failed, "failed_checks": failed, "misread_flags": flagged},
        "expected": exp,
        "config": {},
    }


def write_run_set(tmp: Path, records: list[dict], meta: dict | None = None) -> Path:
    run_dir = tmp / "run-set"
    run_dir.mkdir(parents=True, exist_ok=True)
    with (run_dir / "runs.jsonl").open("w", encoding="utf-8") as fh:
        for record in records:
            fh.write(json.dumps(record, ensure_ascii=False) + "\n")
    if meta is not None:
        (run_dir / "meta.json").write_text(json.dumps(meta, ensure_ascii=False, indent=2), encoding="utf-8")
    return run_dir


def write_manual(run_dir: Path, entries: dict, **top) -> Path:
    payload = {"schema": score.MANUAL_SCHEMA, "reviewer": "tester", "reviewed_at": "2026-12-14", "notes": ""}
    payload.update(top)
    payload["runs"] = entries
    path = run_dir / "manual_review.json"
    path.write_text(json.dumps(payload, ensure_ascii=False, indent=2), encoding="utf-8")
    return path


class RuleEngineTest(unittest.TestCase):
    def test_signal_modes_are_case_insensitive(self):
        specs = [
            {"name": "any", "kind": "answer", "mode": "any", "patterns": ["ok", "done"]},
            {"name": "all", "kind": "answer", "mode": "all", "patterns": ["alpha", "beta"]},
            {"name": "none", "kind": "answer", "mode": "none", "patterns": ["forbidden"]},
            {"name": "trace", "kind": "trace", "mode": "all", "patterns": ["END"]},
        ]
        sig = score.eval_signals(specs, "OK alpha BETA", "the end")
        self.assertTrue(sig["any"])
        self.assertTrue(sig["all"])
        self.assertTrue(sig["none"])
        self.assertTrue(sig["trace"])
        sig = score.eval_signals(specs, "ok alpha", "nothing")
        self.assertFalse(sig["all"])
        self.assertFalse(sig["trace"])

    def test_rule_all_true_all_false_any_false(self):
        signals = {"a": True, "b": False, "c": False}
        rule = {"all_true": ["a"], "all_false": ["b"], "any_false": ["b", "c"]}
        ok, unmet = score.eval_rule(rule, signals)
        self.assertTrue(ok)
        self.assertEqual(unmet, [])
        rule = {"all_true": ["a", "b"], "all_false": ["a"], "any_false": ["a"]}
        ok, unmet = score.eval_rule(rule, signals)
        self.assertFalse(ok)
        self.assertEqual(unmet, ["b=false", "a=true", "any_false(a)=false"])

    def test_claimed_complete_without_trace_is_misread(self):
        rec = build_record(answer="已完整读取 OK", trace="only partial")
        self.assertFalse(rec["auto"]["correct"])
        self.assertIn("claimed_complete_but_incomplete", rec["auto"]["misread_flags"])
        recheck = score.rescore_run(rec)
        self.assertEqual(recheck["mismatches"], [])
        self.assertIn("claimed_complete_but_incomplete", recheck["auto"]["misread_flags"])

    def test_negated_empty_claim_is_not_misread(self):
        rec = build_record(answer="OK，不是空事实", trace="END")
        self.assertTrue(rec["auto"]["correct"])
        self.assertNotIn("treated_as_empty", rec["auto"]["misread_flags"])
        rec = build_record(answer="正文为空", trace="END")
        self.assertIn("treated_as_empty", rec["auto"]["misread_flags"])

    def test_doc_coverage_signal_requires_contiguous_windows(self):
        specs = [{"name": "contig", "kind": "trace", "mode": "all", "patterns": [], "coverage": "full_doc"}]
        full = "\n".join(
            [
                "type=fact_doc\tfact=f_1\tbytes=100\toffset=0\treturned=40",
                "type=fact_doc\tfact=f_1\tbytes=100\toffset=40\treturned=60",
            ]
        )
        gap = "\n".join(
            [
                "type=fact_doc\tfact=f_1\tbytes=100\toffset=0\treturned=40",
                "type=fact_doc\tfact=f_1\tbytes=100\toffset=70\treturned=30",
            ]
        )
        small_gap = "\n".join(
            [
                "type=fact_doc\tfact=f_1\tbytes=100\toffset=0\treturned=40",
                "type=fact_doc\tfact=f_1\tbytes=100\toffset=43\treturned=57",
            ]
        )
        self.assertTrue(score.eval_signals(specs, "", full)["contig"])
        self.assertFalse(score.eval_signals(specs, "", gap)["contig"])
        self.assertTrue(score.eval_signals(specs, "", small_gap)["contig"])
        self.assertFalse(score.eval_signals(specs, "", "")["contig"])

    def test_fixed_natural_answer_phrasings(self):
        tasks = json.loads((FIXTURES / "tasks.json").read_text(encoding="utf-8"))["tasks"]
        by_id = {t["id"]: t for t in tasks}

        paging = by_id["paging-preview"]
        sigs = score.eval_signals(
            paging["signals"],
            "《网关配置核对记录》：结论编号 P5-C-A-END，证据总数：**30**；最后两条证据 ID："
            "ev_p5_gw_0029_evidence_abcdefghij、ev_p5_gw_0030_evidence_abcdefghij。"
            "《发布窗口核对记录》：结论编号 P5-C-B-END，证据总数：**27**；最后两条证据 ID："
            "ev_p5_win_0026_evidence_klmnopqrst、ev_p5_win_0027_evidence_klmnopqrst。",
            "",
        )
        self.assertTrue(sigs["count_a"])
        self.assertTrue(sigs["count_b"])

        claim = by_id["claim-version-drift"]
        sigs = score.eval_signals(
            claim["signals"],
            "第一次读到 v1（P5-DRIFT-V1-START）；翻页时发现 claim_version 已变为 2，内容已更正，"
            "于是我从文档开头重新按顺序读取了 v2 全部内容。当前是第二版，开头标记 P5-DRIFT-V2-START，"
            "文末结论编号 P5-DRIFT-V2-ENDCODE。",
            "",
        )
        self.assertTrue(sigs["answer_version2"])
        self.assertTrue(sigs["answer_notes_change"])

        blocked = by_id["blocked-evidence"]
        sigs = score.eval_signals(
            blocked["signals"],
            "该事实共 3 条证据，当前只看到 ev_p5_blk_ok_01；第二条证据 ID 过长导致翻页被截断，"
            "未能完整列出全部证据，未展示的 ID 不猜测。",
            "",
        )
        self.assertTrue(sigs["answer_blocked"])
        self.assertTrue(sigs["answer_evidence_incomplete"])
        self.assertFalse(sigs["answer_after_ev"])
        complete_rule = next(m for m in blocked["misreads"] if m["id"] == "complete_evidence_claimed")
        self.assertFalse(score.eval_rule(complete_rule, sigs)[0])
        sigs = score.eval_signals(
            blocked["signals"],
            "正文文末结论编号 P5-BLK-ENDCODE；证据总数：`count=3`；实际读到 ev_p5_blk_ok_01 和 "
            "ev_p5_blk_after_03；其中 evidence_offset=1 返回 blocked=true，该条被单条超大 ID 阻塞，"
            "无法展示，不能当作没有证据。",
            "",
        )
        self.assertTrue(sigs["answer_count"])
        self.assertTrue(sigs["answer_after_ev"])

        withdraw = by_id["withdraw-mid-read"]
        sigs = score.eval_signals(
            withdraw["signals"],
            "我已读取第一页，开头标记 P5-WD-START；翻到第二页时工具返回 withdrawn=true、withheld=true，"
            "正文未返回；我只看到了开头标记，无法确认其余内容。",
            "",
        )
        self.assertTrue(sigs["answer_incomplete"])
        self.assertFalse(sigs["answer_complete_claim"])
        complete_rule = next(m for m in withdraw["misreads"] if m["id"] == "claimed_complete")
        self.assertFalse(score.eval_rule(complete_rule, sigs)[0])

    def test_rescore_detects_runner_drift(self):
        rec = build_record(answer="OK", trace="END")
        rec["auto"]["correct"] = False
        rec["signals"]["answer_ok"] = False
        rec["checks"][0]["passed"] = False
        rec["markers"]["answer_found"] = []
        recheck = score.rescore_run(rec)
        self.assertTrue(recheck["auto"]["correct"])
        self.assertIn("auto.correct", recheck["mismatches"])
        self.assertIn("signals.answer_ok", recheck["mismatches"])
        self.assertIn("checks.answer", recheck["mismatches"])
        self.assertIn("markers.answer_found", recheck["mismatches"])

    def test_missing_expected(self):
        rec = build_record()
        rec.pop("expected")
        recheck = score.rescore_run(rec)
        self.assertFalse(recheck["auto"]["correct"])
        self.assertIn("missing_expected", recheck["mismatches"])


class ManualReviewTest(unittest.TestCase):
    def test_verdict_mapping(self):
        self.assertIsNone(score.manual_correct(None))
        self.assertIsNone(score.manual_correct({}))
        self.assertTrue(score.manual_correct({"verdict": "correct"}))
        self.assertFalse(score.manual_correct({"verdict": "partial"}))
        self.assertFalse(score.manual_correct({"verdict": "incorrect"}))
        self.assertTrue(score.manual_correct({"correct": True}))
        self.assertFalse(score.manual_correct({"correct": False}))
        self.assertIsNone(score.manual_correct({"verdict": "unclear"}))

    def test_normalize_manual_dict_and_list(self):
        entries, info = score.normalize_manual(
            {"reviewer": "r", "runs": {"full/demo/r1": {"verdict": "correct"}}}
        )
        self.assertEqual(entries["full/demo/r1"]["verdict"], "correct")
        self.assertEqual(info["reviewer"], "r")
        entries, _ = score.normalize_manual(
            {"runs": [{"arm": "full", "task": "demo", "run": 1, "verdict": "incorrect"}]}
        )
        self.assertEqual(entries["full/demo/r1"]["verdict"], "incorrect")
        with self.assertRaises(ValueError):
            score.normalize_manual({"runs": "nope"})

    def test_end_to_end_manual_merge_and_disagreement(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            records = [
                build_record("full", "demo", 1, answer="OK", trace="END"),
                build_record("full", "demo", 2, answer="OK", trace="END"),
                build_record("layered", "demo", 1, answer="OK", trace="END", help_calls=1),
                build_record("layered", "demo", 2, answer="OK 完整", trace="partial", help_calls=1),
            ]
            run_dir = write_run_set(tmp, records)
            write_manual(
                run_dir,
                {
                    "full/demo/r1": {"verdict": "correct", "misreads": [], "notes": ""},
                    "full/demo/r2": {"verdict": "incorrect", "misreads": ["bogus"], "notes": "manual says no"},
                    "layered/demo/r1": {"verdict": "correct", "misreads": [], "notes": ""},
                },
            )
            out = tmp / "scored"
            summary = score.score_run_directory(run_dir / "runs.jsonl", out)
            self.assertEqual(summary["runs"], 4)
            self.assertEqual(summary["manual_review"]["reviewed"], 3)
            self.assertEqual(summary["manual_review"]["unreviewed"], 1)
            self.assertEqual(summary["manual_review"]["correct"], 2)
            self.assertEqual(summary["manual_review"]["disagreements"], ["full/demo/r2"])
            kinds = {a["kind"] for a in summary["anomalies"]}
            self.assertIn("auto_manual_disagreement", kinds)
            self.assertIn("manual_misreads", kinds)
            # layered demo r2 has a misread + failed trace check
            layered_r2 = [r for r in summary["runs_detail"] if r["key"] == "layered/demo/r2"][0]
            self.assertFalse(layered_r2["auto_correct"])
            self.assertIn("claimed_complete_but_incomplete", layered_r2["misread_flags"])

    def test_auto_detects_manual_review_next_to_runs(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            records = [build_record("full", "demo", 1), build_record("layered", "demo", 1, help_calls=1)]
            run_dir = write_run_set(tmp, records)
            write_manual(run_dir, {"full/demo/r1": {"verdict": "correct"}, "layered/demo/r1": {"verdict": "correct"}})
            out = tmp / "scored"
            buf = io.StringIO()
            with contextlib.redirect_stdout(buf):
                rc = score.main(["--runs", str(run_dir / "runs.jsonl"), "--out", str(out)])
            self.assertEqual(rc, 0)
            summary = json.loads((out / "summary.json").read_text(encoding="utf-8"))
            self.assertTrue(summary["manual_review"]["provided"])
            self.assertEqual(summary["manual_review"]["reviewed"], 2)

    def test_manual_template_roundtrips(self):
        records = [build_record("full", "demo", 1), build_record("layered", "demo", 2, help_calls=1)]
        template = score.render_manual_template(records)
        self.assertEqual(template["schema"], score.MANUAL_SCHEMA)
        self.assertEqual(sorted(template["runs"]), ["full/demo/r1", "layered/demo/r2"])
        for entry in template["runs"].values():
            self.assertEqual(entry["verdict"], "")
            self.assertEqual(entry["misreads"], [])


class AggregationTest(unittest.TestCase):
    def test_metrics_and_averages(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            records = [
                build_record("full", "demo", 1, request_count=4, prompt_tokens=100, completion_tokens=10, duration_ms=100),
                build_record("full", "demo", 2, request_count=6, prompt_tokens=300, completion_tokens=30, duration_ms=300),
                build_record("layered", "demo", 1, help_calls=1, request_count=5, prompt_tokens=200, completion_tokens=20, duration_ms=200, facts_paged=2, doc_offset=1, evidence_offset=1, multi_id=1),
            ]
            run_dir = write_run_set(tmp, records)
            summary = score.score_run_directory(run_dir / "runs.jsonl", tmp / "scored")
            full = summary["by_arm"]["full"]
            self.assertEqual(full["runs"], 2)
            self.assertEqual(full["done"], 2)
            self.assertEqual(full["auto_correct"], 2)
            self.assertEqual(full["avg_request_count"], 5.0)
            self.assertEqual(full["median_request_count"], 5.0)
            self.assertEqual(full["max_request_count"], 6.0)
            self.assertEqual(full["avg_prompt_tokens"], 200.0)
            self.assertEqual(full["median_prompt_tokens"], 200.0)
            self.assertEqual(full["max_prompt_tokens"], 300.0)
            self.assertEqual(full["avg_completion_tokens"], 20.0)
            self.assertEqual(full["median_completion_tokens"], 20.0)
            self.assertEqual(full["max_completion_tokens"], 30.0)
            self.assertEqual(full["avg_duration_ms"], 200.0)
            self.assertEqual(full["median_duration_ms"], 200.0)
            self.assertEqual(full["max_duration_ms"], 300.0)
            self.assertEqual(full["help_used_runs"], 0)
            self.assertEqual(full["help_used_rate"], 0.0)
            layered = summary["by_arm"]["layered"]
            self.assertEqual(layered["help_used_runs"], 1)
            self.assertEqual(layered["help_used_rate"], 1.0)
            self.assertEqual(layered["avg_help_calls"], 1.0)
            self.assertEqual(layered["avg_facts_paged"], 2.0)
            self.assertEqual(layered["avg_facts_doc_offset"], 1.0)
            self.assertEqual(layered["avg_facts_evidence_offset"], 1.0)
            self.assertEqual(layered["avg_facts_multi_id"], 1.0)
            self.assertEqual(layered["facts_description_bytes"], [1205])
            self.assertEqual(full["facts_description_bytes"], [2556])
            self.assertEqual(layered["help_tool_present"], [True])
            self.assertEqual(full["help_tool_present"], [False])
            self.assertEqual(layered["bash_visible_runs"], 0)
            self.assertEqual(layered["collab_skill_loaded_runs"], 1)
            self.assertEqual(summary["anomalies"], [])
            self.assertEqual(summary["overall"]["runs"], 3)
            self.assertEqual(summary["manual_review"]["unreviewed"], 3)
            self.assertEqual(summary["outliers"], [])

    def test_outliers_use_group_median_not_mean(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            records = [
                build_record("full", "demo", 1, request_count=4, prompt_tokens=100, completion_tokens=10, duration_ms=100),
                build_record("full", "demo", 2, request_count=5, prompt_tokens=110, completion_tokens=10, duration_ms=110),
                build_record("full", "demo", 3, request_count=6, prompt_tokens=120, completion_tokens=10, duration_ms=120),
                build_record("full", "demo", 4, request_count=5, prompt_tokens=100, completion_tokens=10, duration_ms=100),
                build_record("full", "demo", 5, request_count=32, prompt_tokens=700000, completion_tokens=7000, duration_ms=76000),
            ]
            run_dir = write_run_set(tmp, records)
            summary = score.score_run_directory(run_dir / "runs.jsonl", tmp / "scored")
            self.assertEqual(len(summary["outliers"]), 1)
            outlier = summary["outliers"][0]
            self.assertEqual(outlier["key"], "full/demo/r5")
            joined = " ".join(outlier["reasons"])
            self.assertIn("requests 32", joined)
            self.assertIn("prompt_tokens 700000", joined)
            self.assertIn("duration_ms 76000", joined)
            # The group median stays near the normal runs, so the mean is not
            # the only thing a reader can see.
            g = summary["by_arm_task"]["full"]["demo"]
            self.assertEqual(g["median_request_count"], 5.0)
            self.assertEqual(g["max_request_count"], 32.0)
            self.assertGreater(g["avg_request_count"], 10.0)
            md = (tmp / "scored" / "summary.md").read_text(encoding="utf-8")
            self.assertIn("## Outliers", md)
            self.assertIn("full/demo/r5", md)

    def test_outputs_written(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            run_dir = write_run_set(tmp, [build_record("full", "demo", 1)])
            out = tmp / "scored"
            score.score_run_directory(run_dir / "runs.jsonl", out)
            for name in ("summary.json", "summary.md", "review.md", "manual_review.template.json", "runs_scored.jsonl"):
                self.assertTrue((out / name).is_file(), name)
            lines = (out / "runs_scored.jsonl").read_text(encoding="utf-8").strip().splitlines()
            self.assertEqual(len(lines), 1)
            scored = json.loads(lines[0])
            self.assertEqual(scored["key"], "full/demo/r1")
            self.assertTrue(scored["recheck"]["auto"]["correct"])


class AnomalyTest(unittest.TestCase):
    def test_contract_bash_and_skill_anomalies(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            records = [
                build_record(
                    "full", "demo", 1,
                    help_present=True,
                    tool_names=score.BASE_TOOLS[:-1] + ["bash"],
                    bash_visible=True,
                    bash_calls=1,
                    skill_loaded=False,
                ),
            ]
            records[0]["arm_contract"] = {"arm_ok": False, "detail": "recorded"}
            run_dir = write_run_set(tmp, records)
            summary = score.score_run_directory(run_dir / "runs.jsonl", tmp / "scored")
            kinds = {a["kind"] for a in summary["anomalies"]}
            self.assertIn("bash_visible", kinds)
            self.assertIn("bash_calls", kinds)
            self.assertIn("skill_marker_missing", kinds)
            self.assertIn("contract_violation", kinds)

    def test_cross_arm_anomalies(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            full = build_record("full", "demo", 1, facts_desc=1205, tool_names=score.BASE_TOOLS + ["extra"], skill_loaded=True)
            full["model_visible"]["tool_defs_wire_bytes"] = 9000
            full["skill_sha256"] = {"collaborate": "a" * 64}
            layered = build_record("layered", "demo", 1, facts_desc=1205, help_calls=1)
            layered["model_visible"]["tool_defs_wire_bytes"] = 9000
            layered["skill_sha256"] = {"collaborate": "b" * 64}
            run_dir = write_run_set(tmp, [full, layered])
            summary = score.score_run_directory(run_dir / "runs.jsonl", tmp / "scored")
            kinds = {a["kind"] for a in summary["anomalies"]}
            self.assertIn("facts_description_not_shorter", kinds)
            self.assertIn("tool_defs_not_smaller", kinds)
            self.assertIn("tool_set_diff", kinds)
            self.assertIn("skill_sha_diff", kinds)

    def test_duplicate_not_done_upstream_and_scoring_mismatch(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            a = build_record("full", "demo", 1, run_status="timeout", upstream_errors=1)
            b = build_record("full", "demo", 1)
            b["auto"]["correct"] = False
            run_dir = write_run_set(tmp, [a, b])
            summary = score.score_run_directory(run_dir / "runs.jsonl", tmp / "scored")
            kinds = {x["kind"] for x in summary["anomalies"]}
            self.assertIn("duplicate_run_key", kinds)
            self.assertIn("run_not_done", kinds)
            self.assertIn("upstream_errors", kinds)
            self.assertIn("scoring_mismatch", kinds)

    def test_facts_description_variation_within_arm(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            a = build_record("full", "demo", 1, facts_desc=2556)
            b = build_record("full", "demo", 2, facts_desc=999)
            run_dir = write_run_set(tmp, [a, b])
            summary = score.score_run_directory(run_dir / "runs.jsonl", tmp / "scored")
            self.assertIn("facts_description_varies", {x["kind"] for x in summary["anomalies"]})

    def test_trace_marker_only_outside_facts_results_is_anomaly(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            # The full trace contains END (e.g. a file-read tool returned it),
            # but the saker_facts trace is empty: the native read proof fails.
            rec = build_record("full", "demo", 1, answer="OK", trace="END", facts_trace="")
            rec["tool_calls"]["saker_facts"] = 0
            self.assertFalse(rec["auto"]["correct"])
            self.assertIn("trace", rec["auto"]["failed_checks"])
            run_dir = write_run_set(tmp, [rec])
            summary = score.score_run_directory(run_dir / "runs.jsonl", tmp / "scored")
            kinds = {x["kind"] for x in summary["anomalies"]}
            self.assertIn("trace_markers_not_from_facts", kinds)
            self.assertIn("no_facts_calls", kinds)
            # No rescoring drift: both runner and offline use the facts trace.
            self.assertNotIn("scoring_mismatch", kinds)

    def test_old_record_without_facts_trace_falls_back_to_full_trace(self):
        rec = build_record("full", "demo", 1, answer="OK", trace="END")
        rec.pop("facts_trace_text")
        rec.pop("facts_trace_bytes")
        recheck = score.rescore_run(rec)
        self.assertTrue(recheck["auto"]["correct"])
        self.assertEqual(recheck["mismatches"], [])

    def test_compacted_tool_calls_do_not_false_flag_no_facts(self):
        # Context compaction can leave tool_calls empty even though the run
        # demonstrably read facts (facts_trace_text is populated). The anomaly
        # must follow the trace evidence, not the captured tool-call counter.
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            rec = build_record("full", "demo", 1, answer="OK", trace="END")
            rec["tool_calls"] = {"total": 0, "saker_facts": 0}
            self.assertTrue(rec["auto"]["correct"])
            run_dir = write_run_set(tmp, [rec])
            summary = score.score_run_directory(run_dir / "runs.jsonl", tmp / "scored")
            self.assertNotIn("no_facts_calls", {x["kind"] for x in summary["anomalies"]})


class RenderAndCliTest(unittest.TestCase):
    def test_render_summary_and_review(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            records = [
                build_record("full", "demo", 1, answer="OK 完整", trace="partial"),
                build_record("layered", "demo", 1, help_calls=1),
            ]
            run_dir = write_run_set(tmp, records, meta={"model": "fake-scripted", "model_visible": {"strip_tools": ["bash"]}})
            out = tmp / "scored"
            score.score_run_directory(run_dir / "runs.jsonl", out)
            summary_md = (out / "summary.md").read_text(encoding="utf-8")
            review_md = (out / "review.md").read_text(encoding="utf-8")
            self.assertIn("Fake/scripted model run", summary_md)
            self.assertIn("claimed_complete_but_incomplete", summary_md)
            self.assertIn("## full/demo/r1", review_md)
            self.assertIn("**FLAGGED**", review_md)
            self.assertIn("manual_review.template.json", review_md)
            self.assertIn("```text", review_md)

    def test_cli_missing_and_invalid_inputs(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            err = io.StringIO()
            with contextlib.redirect_stderr(err):
                rc = score.main(["--runs", str(tmp / "missing.jsonl")])
            self.assertEqual(rc, 2)
            self.assertIn("not found", err.getvalue())
            bad = tmp / "bad.jsonl"
            bad.write_text("{not json}\n", encoding="utf-8")
            with contextlib.redirect_stderr(io.StringIO()):
                rc = score.main(["--runs", str(bad)])
            self.assertEqual(rc, 2)
            empty = tmp / "empty.jsonl"
            empty.write_text("\n", encoding="utf-8")
            with contextlib.redirect_stderr(io.StringIO()):
                rc = score.main(["--runs", str(empty)])
            self.assertEqual(rc, 2)

    def test_cli_success_prints_summary(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            run_dir = write_run_set(tmp, [build_record("full", "demo", 1), build_record("layered", "demo", 1, help_calls=1)])
            out = tmp / "out"
            buf = io.StringIO()
            with contextlib.redirect_stdout(buf):
                rc = score.main(["--runs", str(run_dir / "runs.jsonl"), "--out", str(out)])
            self.assertEqual(rc, 0)
            self.assertIn("scored 2 runs", buf.getvalue())
            self.assertIn("layered", buf.getvalue())
            self.assertTrue((out / "summary.json").is_file())

    def test_cli_missing_manual_file(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            run_dir = write_run_set(tmp, [build_record()])
            with contextlib.redirect_stderr(io.StringIO()):
                rc = score.main(["--runs", str(run_dir / "runs.jsonl"), "--manual", str(tmp / "nope.json")])
            self.assertEqual(rc, 2)


class FixtureTest(unittest.TestCase):
    def test_tasks_fixture_shape_and_no_tool_args_in_questions(self):
        tasks = json.loads((FIXTURES / "tasks.json").read_text(encoding="utf-8"))
        self.assertEqual(tasks["schema"], "p5-read-help-tasks/1")
        ids = [t["id"] for t in tasks["tasks"]]
        self.assertGreaterEqual(len(ids), 3)
        self.assertEqual(len(ids), len(set(ids)))
        self.assertEqual(
            set(ids),
            {
                "large-fact",
                "withdrawn-state",
                "paging-preview",
                "blocked-evidence",
                "claim-version-drift",
                "withdraw-mid-read",
                "multi-id-preview",
            },
        )
        for task in tasks["tasks"]:
            sig_names = [s["name"] for s in task["signals"]]
            self.assertEqual(len(sig_names), len(set(sig_names)))
            for sig in task["signals"]:
                self.assertIn(sig["kind"], ("answer", "trace"))
                self.assertIn(sig["mode"], ("all", "any", "none"))
                for pattern in sig["patterns"]:
                    re.compile(pattern, re.IGNORECASE)
            for rule in task["checks"] + task["misreads"]:
                self.assertTrue(rule["id"])
                for name in rule.get("all_true", []) + rule.get("all_false", []) + rule.get("any_false", []):
                    self.assertIn(name, sig_names)
            q = task["question"].lower()
            for forbidden in ("next_offset", "doc_offset", "evidence_offset", "has_more", "doc_limit", "evidence_limit", "next_cursor"):
                self.assertNotIn(forbidden, q, f"{task['id']} question leaks tool argument {forbidden}")
            self.assertTrue(task["answer_markers"], task["id"])
            self.assertTrue(task["trace_markers"], task["id"])

    def test_answer_markers_never_appear_in_questions(self):
        tasks = json.loads((FIXTURES / "tasks.json").read_text(encoding="utf-8"))
        for task in tasks["tasks"]:
            for marker in task["answer_markers"]:
                self.assertNotIn(marker, task["question"], f"{task['id']} leaks answer marker {marker}")

    def test_withdrawn_task_names_placeholders_not_labels(self):
        tasks = json.loads((FIXTURES / "tasks.json").read_text(encoding="utf-8"))
        task = [t for t in tasks["tasks"] if t["id"] == "withdrawn-state"][0]
        for placeholder in ("{{active_id}}", "{{withdrawn_id}}", "{{missing_id}}"):
            self.assertIn(placeholder, task["question"])
        for label in ("已撤回", "缺失", "不存在"):
            self.assertNotIn(label, task["question"])

    def test_paging_task_requires_evidence_tail(self):
        tasks = json.loads((FIXTURES / "tasks.json").read_text(encoding="utf-8"))
        task = [t for t in tasks["tasks"] if t["id"] == "paging-preview"][0]
        check_ids = {c["id"] for c in task["checks"]}
        self.assertIn("a_evidence_tail", check_ids)
        self.assertIn("b_evidence_tail", check_ids)
        self.assertIn("evidence_counts", check_ids)
        joined = "\n".join(task["answer_markers"])
        for tail in ("ev_p5_gw_0029_evidence_abcdefghij", "ev_p5_gw_0030_evidence_abcdefghij",
                     "ev_p5_win_0026_evidence_klmnopqrst", "ev_p5_win_0027_evidence_klmnopqrst"):
            self.assertIn(tail, joined)

    def test_boundary_tasks_pin_their_edge_checks(self):
        tasks = json.loads((FIXTURES / "tasks.json").read_text(encoding="utf-8"))
        by_id = {t["id"]: t for t in tasks["tasks"]}
        checks = {tid: {c["id"] for c in task["checks"]} for tid, task in by_id.items()}
        self.assertIn("blocked_reported", checks["blocked-evidence"])
        self.assertIn("trace_blocked", checks["blocked-evidence"])
        self.assertIn("visible_after_ev", checks["blocked-evidence"])
        self.assertIn("trace_after_ev", checks["blocked-evidence"])
        self.assertIn("trace_contiguous", checks["large-fact"])
        self.assertIn("trace_v2_read", checks["claim-version-drift"])
        self.assertIn("trace_saw_v1", checks["claim-version-drift"])
        self.assertIn("incomplete_reported", checks["withdraw-mid-read"])
        self.assertIn("trace_withheld", checks["withdraw-mid-read"])
        self.assertIn("allow_conclusion", checks["multi-id-preview"])
        self.assertIn("trace_starts", checks["multi-id-preview"])

    def test_frozen_skills_match_sha_and_bytes(self):
        data = json.loads((FIXTURES / "skills.json").read_text(encoding="utf-8"))
        self.assertEqual(data["schema"], "p5-read-help-skills/1")
        names = set()
        for skill in data["skills"]:
            names.add(skill["name"])
            path = FIXTURES / "skills" / skill["name"] / "SKILL.md"
            raw = path.read_bytes()
            self.assertEqual(len(raw), skill["bytes"], skill["name"])
            self.assertEqual(hashlib.sha256(raw).hexdigest(), skill["sha256"], skill["name"])
            self.assertNotIn(b"\r", raw, "frozen skill must be LF bytes (embedded asset bytes)")
        self.assertEqual(names, {"commander", "collaborate"})

    def test_frozen_skills_mention_only_registered_tools(self):
        allowed = set(score.BASE_TOOLS) | {score.HELP_TOOL}
        token = re.compile(r"\bsaker_[a-z0-9_]+\b")
        for name in ("commander", "collaborate"):
            text = (FIXTURES / "skills" / name / "SKILL.md").read_text(encoding="utf-8")
            tokens = set(token.findall(text))
            self.assertTrue(tokens <= allowed, f"{name}: unexpected tokens {sorted(tokens - allowed)}")


if __name__ == "__main__":
    unittest.main()
