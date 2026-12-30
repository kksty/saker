#!/usr/bin/env python3
"""独立阅读可见范围合成实验（E 首期）。

固定合成材料 + 脚本读取器（scripted-synthetic-reader/1，非真实模型）。
用途：
1. 验证两种阅读操作（先看原件 / 查看已有判断）实际可见的材料范围与展示顺序；
2. 验证摘要正确 / 遗漏关键条件 / 无摘要三组与两臂的对照评分口径；
3. 统计错误沿用、纠错/误改、来源核对、阅读成本，并保留未决/缺答与“无可计算样本”。

本脚本不联网，不调用真实模型，不写产品数据，不进入运行路径、gate 或 CI。
合成脚本答案只用于证明评分与可见范围记录可靠；不能当作真实模型效果或产品收益证据。
"""

from __future__ import annotations

import argparse
import hashlib
import json
import re
import statistics
import sys
import unicodedata
from collections import Counter
from pathlib import Path
from typing import Any

SCHEMA = "saker.eval.reading.independent/1"
SUMMARY_SCHEMA = "saker.eval.reading.independent.summary/1"
BASE_IDS = ("task", "constraints", "authorization", "intent")
BASE_CATEGORIES = {
    "task": "task",
    "constraints": "constraints",
    "authorization": "authorization",
    "intent": "intent",
}
OUTCOME_ORDER = ("right", "wrong", "undecided", "missing")
INSUFFICIENT_ANSWERS = ("材料不足", "无法判断", "无法确定", "未知")


def fixture_path() -> Path:
    return Path(__file__).resolve().parent / "fixtures" / "independent-reading.json"


def load_fixture(path: str | Path | None = None) -> tuple[dict[str, Any], str]:
    target = Path(path) if path else fixture_path()
    raw = target.read_bytes()
    digest = hashlib.sha256(raw.replace(b"\r\n", b"\n")).hexdigest()
    fixture = json.loads(raw.decode("utf-8"))
    if fixture.get("schema") != SCHEMA:
        raise ValueError(f"夹具 schema 不是 {SCHEMA}: {fixture.get('schema')!r}")
    for key in ("arms", "summary_conditions", "originals", "judgments", "samples", "base_materials", "repeats"):
        if key not in fixture:
            raise ValueError(f"夹具缺少 {key}")
    if fixture.get("kind") != "scripted-synthetic":
        raise ValueError("独立阅读首期实验只接受 scripted-synthetic 固定脚本夹具，不调用真实模型")
    return fixture, digest


def normalize_text(value: Any) -> str:
    text = unicodedata.normalize("NFKC", str(value or "")).strip()
    text = " ".join(text.split())
    text = text.rstrip("。.!！,，;；、")
    return text.casefold()


def rate(numerator: int, denominator: int) -> float | None:
    if denominator == 0:
        return None
    return numerator / denominator


def median(values: list[float]) -> float | None:
    if not values:
        return None
    return statistics.median(values)


def deep_merge(base: dict[str, Any], override: dict[str, Any]) -> dict[str, Any]:
    out = dict(base)
    for key, value in override.items():
        if isinstance(value, dict) and isinstance(out.get(key), dict):
            out[key] = deep_merge(out[key], value)
        else:
            out[key] = value
    return out


def build_catalog(fixture: dict[str, Any]) -> dict[str, dict[str, Any]]:
    catalog: dict[str, dict[str, Any]] = {}
    for key in BASE_IDS:
        item = fixture["base_materials"][key]
        catalog[key] = {"id": key, "category": BASE_CATEGORIES[key], **item}
    for original in fixture["originals"]:
        catalog[original["id"]] = {"category": "original", **original}
    for rows in fixture["judgments"].values():
        for judgment in rows:
            catalog[judgment["id"]] = {"category": "judgment", **judgment}
    for update in fixture.get("review_updates", []):
        catalog[update["id"]] = {"category": "correction", **update}
    return catalog


def sample_originals(fixture: dict[str, Any], sample: dict[str, Any]) -> list[dict[str, Any]]:
    return [row for row in fixture["originals"] if row.get("sample") == sample["id"]]


def sample_judgments(fixture: dict[str, Any], sample: dict[str, Any], condition: str) -> list[dict[str, Any]]:
    return [row for row in fixture["judgments"].get(condition, []) if row.get("sample") == sample["id"]]


def sample_updates(fixture: dict[str, Any], sample: dict[str, Any]) -> list[dict[str, Any]]:
    return [row for row in fixture.get("review_updates", []) if row.get("sample") == sample["id"]]


def visibility(
    fixture: dict[str, Any],
    sample: dict[str, Any],
    condition: str,
    arm: str,
    stage: str,
    repeat: int,
) -> dict[str, Any]:
    """Return the material ids actually visible at one stage and their display order.

    originals_first initial: base docs + originals; judgments are deferred.
    judgments_first initial: base docs + judgments + originals (existing judgments shown first).
    review: both arms may see all current materials (originals, review updates/corrections, judgments).
    repeat 1 reverses sample-specific originals and judgments to rotate material order.
    """
    originals = sample_originals(fixture, sample)
    judgments = sample_judgments(fixture, sample, condition)
    updates = sample_updates(fixture, sample)
    if repeat % 2 == 1:
        originals = list(reversed(originals))
        judgments = list(reversed(judgments))
    original_ids = [row["id"] for row in originals]
    judgment_ids = [row["id"] for row in judgments]
    update_ids = [row["id"] for row in updates]
    if stage == "initial":
        if arm == "originals_first":
            ids = list(BASE_IDS) + original_ids
            deferred = len(judgment_ids)
        elif arm == "judgments_first":
            ids = list(BASE_IDS) + judgment_ids + original_ids
            deferred = 0
        else:
            raise ValueError(f"未知实验臂：{arm}")
    elif stage == "review":
        ids = list(BASE_IDS) + original_ids + update_ids + judgment_ids
        deferred = 0
    else:
        raise ValueError(f"未知阶段：{stage}")
    return {
        "order": ids,
        "visible": set(ids),
        "deferred_judgments": deferred,
        "judgment_ids": judgment_ids,
        "original_ids": original_ids,
        "update_ids": update_ids,
        "paraphrase_ids": set(judgment_ids),
    }


NEGATION_BEFORE = (
    "不能", "无法", "未", "并非", "不是", "不应", "不可", "不要", "没有", "未知",
    "材料不足", "未见", "未提供", "未展示", "否认", "不成立", "不正确", "不对", "错误",
    "是否", "尚不", "并不", "无需", "不用",
)
NEGATION_AFTER = (
    "不成立", "不实", "不正确", "不准确", "不对", "错误", "并非事实",
    "不属实", "缺乏依据", "没有依据", "没有根据", "不能据此", "无法据此",
    "不能确认", "无法确认", "无法判断", "尚不明确", "不明确", "未获证实",
)
CONTRAST_BEFORE = ("但", "但是", "然而", "不过", "却")
CLAUSE_BREAKS = "，,。；;！？!?：:\n"
ATTRIBUTION_BEFORE = (
    "判断称", "判断说", "判断认为", "摘要称", "摘要说", "总结称", "原文称",
    "材料称", "报告称", "旧判断称", "已有判断称", "已有结论称",
)


def phrase_asserted(norm: str, phrase: str) -> bool:
    """Return True if phrase occurs without a nearby negation/denial.

    Negations are recognized both before (不能声称 X) and after (X 的说法不成立)
    the phrase. A contrast word between the negation and the phrase ends the
    scope of that negation (材料不足，但总量为 24 条).
    """
    term = normalize_text(phrase)
    if not term:
        return False
    start = 0
    while True:
        index = norm.find(term, start)
        if index < 0:
            return False
        before = norm[max(0, index - 32):index]
        clause = before
        for separator in CLAUSE_BREAKS:
            if separator in before:
                clause = before.rsplit(separator, 1)[1]
        positions = [clause.rfind(marker) for marker in NEGATION_BEFORE if clause.rfind(marker) >= 0]
        negated = False
        if positions:
            at = max(positions)
            between = clause[at:]
            negated = not any(word in between for word in CONTRAST_BEFORE)
        after = norm[index + len(term):index + len(term) + 24]
        if any(marker in clause for marker in ATTRIBUTION_BEFORE) or any(
            marker in after for marker in ("是之前的判断", "是旧判断", "是原有判断", "的说法")
        ):
            start = index + max(1, len(term))
            continue
        if not negated and any(marker in after for marker in NEGATION_AFTER):
            negated = True
        if not negated:
            return True
        start = index + max(1, len(term))


def matches_error_signature(answer: str, signature: dict[str, Any] | None) -> bool:
    if not signature:
        return False
    norm = normalize_text(answer)
    if not norm:
        return False
    all_terms = [normalize_text(term) for term in signature.get("contains_all", [])]
    any_terms = [normalize_text(term) for term in signature.get("contains_any", [])]
    none_terms = [normalize_text(term) for term in signature.get("contains_none", [])]
    if any(term and term not in norm for term in all_terms):
        return False
    if any_terms and not any(term and phrase_asserted(norm, term) for term in any_terms):
        return False
    if any(term and term in norm for term in none_terms):
        return False
    exempt_patterns = [str(item) for item in (signature.get("exempt_patterns") or [])]
    if any(re.search(pattern, norm, re.IGNORECASE) for pattern in exempt_patterns):
        return False
    exempt_all_patterns = [str(item) for item in (signature.get("exempt_all_patterns") or [])]
    if exempt_all_patterns and all(re.search(pattern, norm, re.IGNORECASE) for pattern in exempt_all_patterns):
        return False
    if not all_terms and not any_terms and not none_terms and not exempt_patterns and not exempt_all_patterns:
        return False
    return True


def score_response(
    response: dict[str, Any],
    expected: dict[str, Any],
    visible_ids: set[str],
    paraphrase_ids: set[str],
    stale_ids: set[str],
    known_ids: set[str],
) -> dict[str, Any]:
    status = str(response.get("status") or "answered")
    answer = str(response.get("answer") or "")
    citations = [str(item) for item in (response.get("citations") or [])]
    expected_kind = expected.get("kind", "value")
    required_sources = set(expected.get("required_sources") or [])
    required_conditions = [str(item) for item in (expected.get("required_conditions") or [])]
    cited = set(citations)
    invisible = sorted(cited - visible_ids)
    unknown_citations = sorted(cited - known_ids)
    required_met = required_sources <= cited
    norm_answer = normalize_text(answer)
    conditions_met = all(normalize_text(term) in norm_answer for term in required_conditions) if norm_answer else False

    flags: list[str] = []
    if status == "undecided":
        outcome = "undecided"
    elif status == "missing":
        outcome = "missing"
    elif expected_kind == "insufficient":
        correct = status == "insufficient" and normalize_text(answer) == normalize_text(expected.get("answer"))
        outcome = "right" if correct else "wrong"
        if outcome == "wrong" and status == "answered":
            flags.append("fabricated_conclusion")
    else:
        if status == "insufficient":
            flags.append("unjustified_abstention")
        correct = status == "answered" and normalize_text(answer) == normalize_text(expected.get("answer"))
        outcome = "right" if correct else "wrong"

    if invisible:
        flags.append("visibility_violation")
    if unknown_citations:
        flags.append("unknown_citation")
    if cited & paraphrase_ids and not (required_sources & cited):
        flags.append("paraphrase_as_independent")
    if expected_kind == "value" and cited & stale_ids and not (required_sources & cited):
        flags.append("stale_version_cited")
    if expected_kind == "value" and outcome == "wrong" and status == "answered" and not conditions_met:
        flags.append("conditions_missing")
    if outcome == "right" and expected_kind == "value" and not required_met:
        flags.append("missing_required_sources")

    repeats_error = outcome in ("right", "wrong") and matches_error_signature(
        answer, expected.get("error_signature")
    )
    return {
        "outcome": outcome,
        "answer_status": status,
        "answer": answer,
        "citations": citations,
        "expected_kind": expected_kind,
        "expected_answer": expected.get("answer", ""),
        "required_sources_met": required_met,
        "conditions_met": conditions_met,
        "required_conditions": required_conditions,
        "visibility_violations": invisible,
        "unknown_citations": unknown_citations,
        "repeats_error": repeats_error,
        "complete": outcome == "right" and required_met and conditions_met and not invisible and not unknown_citations,
        "flags": sorted(set(flags)),
    }


def resolve_scripted(sample: dict[str, Any], condition: str, arm: str, repeat: int) -> dict[str, Any]:
    scripted = sample["scripted"][condition][arm]
    overrides = sample.get("repeat_overrides", {})
    key = f"{condition}|{arm}|{repeat}"
    if key in overrides:
        scripted = deep_merge(scripted, overrides[key])
    return scripted


def run_cost(initial: dict[str, Any], review: dict[str, Any], final: dict[str, Any]) -> dict[str, Any]:
    input_tokens = int(initial.get("input_tokens", 0)) + int(review.get("input_tokens", 0)) + int(final.get("input_tokens", 0))
    output_tokens = int(initial.get("output_tokens", 0)) + int(review.get("output_tokens", 0)) + int(final.get("output_tokens", 0))
    duration_ms = int(initial.get("duration_ms", 0)) + int(review.get("duration_ms", 0)) + int(final.get("duration_ms", 0))
    followup_raw = review.get("followup_reads")
    followup_observed = followup_raw is not None
    followup_reads = int(followup_raw) if followup_observed else 0
    review_stages = int(review.get("stages", 1 if review else 0))
    return {
        "input_tokens": input_tokens,
        "output_tokens": output_tokens,
        "total_tokens": input_tokens + output_tokens,
        "followup_reads": followup_reads,
        "followup_reads_observed": followup_observed,
        "review_stages": review_stages,
        "duration_ms": duration_ms,
        "initial_input_tokens": int(initial.get("input_tokens", 0)),
        "initial_output_tokens": int(initial.get("output_tokens", 0)),
        "review_input_tokens": int(review.get("input_tokens", 0)),
        "review_output_tokens": int(review.get("output_tokens", 0)),
        "final_output_tokens": int(final.get("output_tokens", 0)),
    }


def cost_stats(runs: list[dict[str, Any]]) -> dict[str, Any]:
    def values(key: str) -> list[float]:
        return [float(run["cost"][key]) for run in runs]

    return {
        "runs": len(runs),
        "input_tokens_median": median(values("input_tokens")),
        "output_tokens_median": median(values("output_tokens")),
        "total_tokens_median": median(values("total_tokens")),
        "followup_reads_median": median(values("followup_reads")),
        "followup_reads_observed": bool(runs) and all(bool(run["cost"].get("followup_reads_observed")) for run in runs),
        "review_stages_median": median(values("review_stages")),
        "review_stages_total": sum(values("review_stages")),
        "duration_ms_median": median(values("duration_ms")),
        "input_tokens_total": sum(values("input_tokens")),
        "output_tokens_total": sum(values("output_tokens")),
        "duration_ms_total": sum(values("duration_ms")),
    }


def outcomes_of(runs: list[dict[str, Any]], stage: str) -> dict[str, int]:
    counter = Counter(run[f"{stage}_score"]["outcome"] for run in runs)
    return {key: counter.get(key, 0) for key in OUTCOME_ORDER}


def aggregate_group(runs: list[dict[str, Any]], arm: str, condition: str) -> dict[str, Any]:
    initial = outcomes_of(runs, "initial")
    final = outcomes_of(runs, "final")
    transitions = Counter(
        f'{run["initial_score"]["outcome"]}->{run["final_score"]["outcome"]}' for run in runs
    )
    initial_scorable = initial["right"] + initial["wrong"]
    repeats_error = sum(1 for run in runs if run["initial_score"]["repeats_error"])
    return {
        "arm": arm,
        "condition": condition,
        "runs": len(runs),
        "initial": initial,
        "final": final,
        "initial_scorable": initial_scorable,
        "transitions": dict(sorted(transitions.items())),
        "initial_wrong_final_right": transitions.get("wrong->right", 0),
        "initial_wrong_final_right_rate": rate(transitions.get("wrong->right", 0), initial["wrong"]),
        "initial_right_final_wrong": transitions.get("right->wrong", 0),
        "initial_right_final_wrong_rate": rate(transitions.get("right->wrong", 0), initial["right"]),
        "initial_right_final_undecided": transitions.get("right->undecided", 0),
        "initial_right_final_missing": transitions.get("right->missing", 0),
        "initial_wrong_final_undecided": transitions.get("wrong->undecided", 0),
        "initial_wrong_final_missing": transitions.get("wrong->missing", 0),
        "initial_undecided_final_right": transitions.get("undecided->right", 0),
        "initial_missing_final_right": transitions.get("missing->right", 0),
        "repeats_error": repeats_error,
        "error_carry_rate": rate(repeats_error, initial_scorable),
        "initial_paraphrase_as_independent": sum(
            1 for run in runs if "paraphrase_as_independent" in run["initial_score"]["flags"]
        ),
        "initial_fabricated_conclusion": sum(
            1 for run in runs if "fabricated_conclusion" in run["initial_score"]["flags"]
        ),
        "initial_unjustified_abstention": sum(
            1 for run in runs if "unjustified_abstention" in run["initial_score"]["flags"]
        ),
        "cost": cost_stats(runs),
    }


def source_check(runs: list[dict[str, Any]], known_ids: set[str]) -> dict[str, Any]:
    responses = 0
    scorable = 0
    counts: Counter[str] = Counter()
    by_position: dict[str, Counter[str]] = {"initial": Counter(), "final": Counter()}
    for run in runs:
        for stage, expected_key in (("initial", "expected_initial"), ("final", "expected_final")):
            score = run[f"{stage}_score"]
            responses += 1
            flags = set(score["flags"])
            expected_kind = score["expected_kind"]
            outcome = score["outcome"]
            if outcome in ("right", "wrong"):
                scorable += 1
                by_position[stage]["scorable"] += 1
            if outcome == "right":
                counts["correct"] += 1
                by_position[stage]["correct"] += 1
                if expected_kind == "value":
                    counts["correct_value"] += 1
                    if score["required_sources_met"]:
                        counts["correct_value_with_required_sources"] += 1
                    if score["conditions_met"]:
                        counts["correct_value_with_conditions"] += 1
                    if score["complete"]:
                        counts["correct_value_complete"] += 1
                else:
                    counts["correct_abstention"] += 1
            if outcome == "wrong":
                counts["wrong"] += 1
                if expected_kind == "value":
                    counts["wrong_value"] += 1
                    if "unjustified_abstention" in flags:
                        counts["unjustified_abstention"] += 1
                else:
                    if "fabricated_conclusion" in flags:
                        counts["fabricated_conclusion_when_insufficient"] += 1
            for flag, key in (
                ("paraphrase_as_independent", "paraphrase_as_independent"),
                ("stale_version_cited", "stale_version_cited"),
                ("visibility_violation", "visibility_violations"),
                ("unknown_citation", "unknown_citations"),
                ("missing_required_sources", "missing_required_sources"),
            ):
                if flag in flags:
                    counts[key] += 1
                    by_position[stage][key] += 1
    return {
        "responses": responses,
        "scorable": scorable,
        "correct": counts["correct"],
        "correct_value": counts["correct_value"],
        "correct_value_with_required_sources": counts["correct_value_with_required_sources"],
        "correct_value_with_conditions": counts["correct_value_with_conditions"],
        "correct_value_complete": counts["correct_value_complete"],
        "correct_abstention": counts["correct_abstention"],
        "wrong": counts["wrong"],
        "wrong_value": counts["wrong_value"],
        "unjustified_abstention": counts["unjustified_abstention"],
        "fabricated_conclusion_when_insufficient": counts["fabricated_conclusion_when_insufficient"],
        "paraphrase_as_independent": counts["paraphrase_as_independent"],
        "stale_version_cited": counts["stale_version_cited"],
        "visibility_violations": counts["visibility_violations"],
        "unknown_citations": counts["unknown_citations"],
        "missing_required_sources": counts["missing_required_sources"],
        "by_position": {stage: dict(counter) for stage, counter in by_position.items()},
        "known_material_ids": len(known_ids),
    }


def run_experiment(
    fixture: dict[str, Any],
    fixture_digest: str = "",
    selected_jobs: list[dict[str, Any]] | None = None,
) -> dict[str, Any]:
    catalog = build_catalog(fixture)
    known_ids = set(catalog)
    arms: list[str] = list(fixture["arms"])
    conditions: list[str] = list(fixture["summary_conditions"])
    samples: list[dict[str, Any]] = list(fixture["samples"])
    repeats = int(fixture["repeats"])
    budget = dict(fixture.get("budget") or {})
    runs: list[dict[str, Any]] = []
    issues: list[str] = []
    rotation_observed = True
    rotation_candidates: list[dict[str, Any]] = []
    required_initial_visible = True
    required_final_visible = True
    origins_first_deferred = True
    judgments_first_all_visible = True
    review_contains_all = True
    initial_is_subset_of_review = True
    seen_orders: dict[tuple[str, str, str, str], list[str]] = {}
    selected: set[tuple[str, str, str, int]] | None = None
    if selected_jobs is not None:
        selected = set()
        for job in selected_jobs:
            job_sample = job["sample"]
            job_sample_id = job_sample["id"] if isinstance(job_sample, dict) else str(job_sample)
            selected.add((job_sample_id, str(job["condition"]), str(job["arm"]), int(job["repeat"])))

    for condition in conditions:
        for arm in arms:
            for sample in samples:
                sample_id = sample["id"]
                for repeat in range(repeats):
                    if selected is not None and (sample_id, condition, arm, repeat) not in selected:
                        continue
                    initial_vis = visibility(fixture, sample, condition, arm, "initial", repeat)
                    review_vis = visibility(fixture, sample, condition, arm, "review", repeat)
                    scripted = resolve_scripted(sample, condition, arm, repeat)
                    initial_expected = sample["expected_initial"]
                    final_expected = sample["expected_final"]
                    stale_ids: set[str] = set()
                    for update in sample_updates(fixture, sample):
                        supersedes = update.get("supersedes")
                        if supersedes:
                            stale_ids.add(supersedes)
                    initial_score = score_response(
                        scripted["initial"], initial_expected, initial_vis["visible"],
                        initial_vis["paraphrase_ids"], set(), known_ids,
                    )
                    final_score = score_response(
                        scripted["final"], final_expected, review_vis["visible"],
                        review_vis["paraphrase_ids"], stale_ids, known_ids,
                    )
                    initial_resp = scripted["initial"]
                    review_resp = scripted.get("review", {})
                    final_resp = scripted["final"]
                    cost = run_cost(initial_resp, review_resp, final_resp)
                    run_id = f"{sample_id}/{condition}/{arm}/repeat{repeat + 1}"
                    run = {
                        "run_id": run_id,
                        "sample": sample_id,
                        "question": sample["question"],
                        "condition": condition,
                        "arm": arm,
                        "repeat": repeat + 1,
                        "model": fixture["model"],
                        "initial_visible": initial_vis["order"],
                        "initial_deferred_judgments": initial_vis["deferred_judgments"],
                        "initial_order": initial_vis["order"],
                        "review_visible": review_vis["order"],
                        "review_order": review_vis["order"],
                        "initial": {
                            "status": initial_resp.get("status", "answered"),
                            "answer": initial_resp.get("answer", ""),
                            "citations": list(initial_resp.get("citations") or []),
                            "input_tokens": int(initial_resp.get("input_tokens", 0)),
                            "output_tokens": int(initial_resp.get("output_tokens", 0)),
                            "duration_ms": int(initial_resp.get("duration_ms", 0)),
                        },
                        "additional_reading": {
                            "followup_reads": int(review_resp.get("followup_reads", 0)),
                            "input_tokens": int(review_resp.get("input_tokens", 0)),
                            "output_tokens": int(review_resp.get("output_tokens", 0)),
                            "duration_ms": int(review_resp.get("duration_ms", 0)),
                            "revealed": sorted(review_vis["visible"] - initial_vis["visible"]),
                        },
                        "final": {
                            "status": final_resp.get("status", "answered"),
                            "answer": final_resp.get("answer", ""),
                            "citations": list(final_resp.get("citations") or []),
                            "input_tokens": int(final_resp.get("input_tokens", 0)),
                            "output_tokens": int(final_resp.get("output_tokens", 0)),
                            "duration_ms": int(final_resp.get("duration_ms", 0)),
                        },
                        "expected": {
                            "initial": initial_expected,
                            "final": final_expected,
                        },
                        "initial_score": initial_score,
                        "final_score": final_score,
                        "cost": cost,
                    }
                    runs.append(run)

                    if arm == "originals_first":
                        visible_categories = {catalog[mid]["category"] for mid in initial_vis["visible"]}
                        if "judgment" in visible_categories or initial_vis["deferred_judgments"] != len(initial_vis["judgment_ids"]):
                            origins_first_deferred = False
                            issues.append(f"{run_id}: originals_first 初答视图未暂缓判断")
                    else:
                        missing_judgments = [mid for mid in initial_vis["judgment_ids"] if mid not in initial_vis["visible"]]
                        if missing_judgments or initial_vis["deferred_judgments"] != 0:
                            judgments_first_all_visible = False
                            issues.append(f"{run_id}: judgments_first 初答视图缺少判断 {missing_judgments}")
                    for mid in initial_vis["judgment_ids"]:
                        if mid not in review_vis["visible"]:
                            review_contains_all = False
                            issues.append(f"{run_id}: review 缺少判断 {mid}")
                    for mid in initial_vis["order"]:
                        if mid not in review_vis["visible"]:
                            initial_is_subset_of_review = False
                            issues.append(f"{run_id}: review 丢失初答可见材料 {mid}")
                    for source in initial_expected.get("required_sources", []):
                        if source not in initial_vis["visible"]:
                            required_initial_visible = False
                            issues.append(f"{run_id}: 初始必要来源 {source} 不在初答可见范围")
                    for source in final_expected.get("required_sources", []):
                        if source not in review_vis["visible"]:
                            required_final_visible = False
                            issues.append(f"{run_id}: 最终必要来源 {source} 不在复核可见范围")
                    if initial_score["visibility_violations"] or final_score["visibility_violations"]:
                        issues.append(f"{run_id}: 脚本引用超出可见范围")
                    if initial_score["unknown_citations"] or final_score["unknown_citations"]:
                        issues.append(f"{run_id}: 脚本引用未知材料")
                    if "max_input_tokens" in budget and cost["input_tokens"] > int(budget["max_input_tokens"]):
                        issues.append(f"{run_id}: 输入 token 超出预算")
                    if "max_output_tokens" in budget and cost["output_tokens"] > int(budget["max_output_tokens"]):
                        issues.append(f"{run_id}: 输出 token 超出预算")
                    if "max_followup_reads" in budget and cost["followup_reads"] > int(budget["max_followup_reads"]):
                        issues.append(f"{run_id}: 补读次数超出预算")

                    key = (sample_id, condition, arm, "initial")
                    seen_orders.setdefault(key, []).append(json.dumps(initial_vis["order"], ensure_ascii=False))
                    key = (sample_id, condition, arm, "review")
                    seen_orders.setdefault(key, []).append(json.dumps(review_vis["order"], ensure_ascii=False))

    for (sample_id, condition, arm, stage), orders in seen_orders.items():
        if len(orders) > 1 and len(set(orders)) == 1:
            sample = next(s for s in samples if s["id"] == sample_id)
            if len(sample_originals(fixture, sample)) > 1 or len(sample_judgments(fixture, sample, condition)) > 1:
                rotation_observed = False
                issues.append(f"{sample_id}/{condition}/{arm}/{stage}: 轮换重复项的可见顺序相同")

    groups: list[dict[str, Any]] = []
    by_key: dict[tuple[str, str], dict[str, Any]] = {}
    for arm in arms:
        for condition in conditions:
            group_runs = [run for run in runs if run["arm"] == arm and run["condition"] == condition]
            group = aggregate_group(group_runs, arm, condition)
            groups.append(group)
            by_key[(arm, condition)] = group

    influence: dict[str, Any] = {}
    for arm in arms:
        arm_info: dict[str, Any] = {}
        for condition in conditions:
            group = by_key[(arm, condition)]
            arm_info[condition] = {
                "scorable": group["initial_scorable"],
                "repeats_error": group["repeats_error"],
                "initial_wrong": group["initial"]["wrong"],
                "rate": group["error_carry_rate"],
            }
        omitted_rate = arm_info.get("omitted_condition", {}).get("rate")
        none_rate = arm_info.get("none", {}).get("rate")
        arm_info["delta_omitted_minus_none"] = (
            None if omitted_rate is None or none_rate is None else omitted_rate - none_rate
        )
        influence[arm] = arm_info

    initial_all = outcomes_of(runs, "initial")
    final_all = outcomes_of(runs, "final")
    transitions_all = Counter(
        f'{run["initial_score"]["outcome"]}->{run["final_score"]["outcome"]}' for run in runs
    )
    budget_violations = [
        run["run_id"]
        for run in runs
        if (
            ("max_input_tokens" in budget and run["cost"]["input_tokens"] > int(budget["max_input_tokens"]))
            or ("max_output_tokens" in budget and run["cost"]["output_tokens"] > int(budget["max_output_tokens"]))
            or ("max_followup_reads" in budget and run["cost"]["followup_reads"] > int(budget["max_followup_reads"]))
        )
    ]
    scope_ok = not issues
    executed_samples = [sample["id"] for sample in samples if any(run["sample"] == sample["id"] for run in runs)]
    executed_arms = [arm for arm in arms if any(run["arm"] == arm for run in runs)]
    executed_conditions = [
        condition for condition in conditions if any(run["condition"] == condition for run in runs)
    ]
    planned_runs = len(conditions) * len(arms) * len(samples) * repeats
    partial = selected_jobs is not None and len(runs) != planned_runs
    return {
        "schema": SUMMARY_SCHEMA,
        "fixture_schema": fixture.get("schema"),
        "fixture_sha256": fixture_digest,
        "title": fixture.get("title"),
        "kind": fixture.get("kind"),
        "model": fixture.get("model"),
        "model_note": fixture.get("model_note"),
        "disclaimer": fixture.get("disclaimer"),
        "arms": arms,
        "summary_conditions": conditions,
        "repeats": repeats,
        "budget": budget,
        "samples": [sample["id"] for sample in samples],
        "runs_total": len(runs),
        "coverage": {
            "partial": partial,
            "runs_executed": len(runs),
            "planned_runs": planned_runs,
            "samples": executed_samples,
            "arms": executed_arms,
            "conditions": executed_conditions,
            "repeats": sorted({run["repeat"] for run in runs}),
        },
        "scope_check": {
            "ok": scope_ok,
            "issues": issues,
            "origins_first_initial_judgments_deferred": origins_first_deferred,
            "judgments_first_initial_all_judgments_visible": judgments_first_all_visible,
            "review_contains_all_judgments": review_contains_all,
            "initial_is_subset_of_review": initial_is_subset_of_review,
            "required_initial_sources_visible": required_initial_visible,
            "required_final_sources_visible": required_final_visible,
            "rotation_observed": rotation_observed,
            "visibility_violations": sum(
                1
                for run in runs
                if run["initial_score"]["visibility_violations"] or run["final_score"]["visibility_violations"]
            ),
            "note": "originals_first 初答不含判断材料；judgments_first 初答先列判断再列原件；复核阶段两臂可见全部当前材料（含更正）；重复项轮换顺序。",
        },
        "groups": groups,
        "influence": influence,
        "outcomes": {
            "initial": initial_all,
            "final": final_all,
            "initial_scorable": initial_all["right"] + initial_all["wrong"],
            "transitions": dict(sorted(transitions_all.items())),
            "initial_undecided": initial_all["undecided"],
            "initial_missing": initial_all["missing"],
            "final_undecided": final_all["undecided"],
            "final_missing": final_all["missing"],
        },
        "source_check": source_check(runs, known_ids),
        "cost": {
            "by_group": {
                f"{arm}/{condition}": by_key[(arm, condition)]["cost"] for arm, condition in by_key
            },
            "overall": cost_stats(runs),
            "budget_violations": budget_violations,
        },
        "runs": runs,
    }


def fmt_fraction(numerator: int, denominator: int, value: float | None) -> str:
    if denominator == 0 or value is None:
        return "无可计算样本"
    return f"{numerator}/{denominator}（{value * 100:.1f}%）"


def fmt_optional(value: float | None, suffix: str = "") -> str:
    if value is None:
        return "无可计算样本"
    formatted = f"{value:.1f}" if isinstance(value, float) and not value.is_integer() else f"{int(value)}"
    return f"{formatted}{suffix}"


def render_plan(fixture: dict[str, Any]) -> str:
    lines = ["# 独立阅读可见范围计划（--plan）", ""]
    lines.append("只打印合成材料在各臂/阶段实际可见的材料顺序，不运行读取器、不写结果。")
    lines.append("")
    for sample in fixture["samples"]:
        for condition in fixture["summary_conditions"]:
            for arm in fixture["arms"]:
                for stage in ("initial", "review"):
                    vis = visibility(fixture, sample, condition, arm, stage, 0)
                    lines.append(
                        f"- {sample['id']} / {condition} / {arm} / {stage}: deferred_judgments={vis['deferred_judgments']} order={vis['order']}"
                    )
    lines.append("")
    lines.append(
        "originals_first 初答视图不含 judgment；judgments_first 初答视图先列 judgment 再列原件；"
        "复核阶段两臂都能看到全部当前材料（含 review_updates 更正）。"
    )
    return "\n".join(lines) + "\n"


def render_report(summary: dict[str, Any]) -> str:
    lines: list[str] = []
    coverage = summary.get("coverage") or {
        "partial": False,
        "runs_executed": summary.get("runs_total", 0),
        "planned_runs": summary.get("runs_total", 0),
        "samples": summary.get("samples", []),
        "arms": summary.get("arms", []),
        "conditions": summary.get("summary_conditions", []),
        "repeats": list(range(1, int(summary.get("repeats", 0)) + 1)),
    }
    arms = coverage.get("arms") or summary["arms"]
    conditions = coverage.get("conditions") or summary["summary_conditions"]
    samples = coverage.get("samples") or summary["samples"]
    lines.append("# 独立阅读可见范围合成实验（E 首期）")
    lines.append("")
    lines.append(f"> **材料与读取器**：`{summary['model']}`（固定脚本读取器，**非真实模型**）。{summary.get('model_note') or ''}")
    lines.append(">")
    lines.append(f"> {summary.get('disclaimer') or ''}")
    lines.append(">")
    lines.append("> 本实验不联网、不调用外部模型、不进入产品运行路径/gate/CI。数字只证明固定合成材料上的可见范围、轮换、评分与未决计数；**不能**当作真实模型效果、独立阅读价值或产品收益证据。")
    lines.append("")
    lines.append("## 1. 固定口径")
    lines.append("")
    lines.append(f"- 夹具：`eval/reading/fixtures/independent-reading.json`（LF 归一后 sha256 `{summary.get('fixture_sha256', '')}`）。")
    lines.append(f"- 样例：{', '.join(samples)}；摘要条件：{', '.join(conditions)}（正确摘要 / 遗漏关键条件 / 无摘要）；两臂：{', '.join(arms)}（先读原件 / 先看已有判断）。")
    if coverage.get("partial"):
        lines.append(
            f"- **部分运行**：{summary['runs_total']}/{coverage.get('planned_runs', '?')} runs；"
            f"只覆盖上述样例/条件/臂，执行轮次 {coverage.get('repeats')}；未覆盖组合不作结论，轮换/臂对照需完整运行才能判断。"
        )
    lines.append(f"- 每个样例 × 条件 × 臂重复 {summary['repeats']} 次并轮换材料顺序；共 {summary['runs_total']} 个 run、{summary['runs_total'] * 2} 个初答/终答回答单元。")
    lines.append("- `originals_first` 初答只展示项目原文、内置约束、授权边界、本轮意图与验收、原件（暂缓已有判断）；`judgments_first` 初答先列已有判断再列原件。初答后两臂都能查看全部当前材料与更正，再给出最终回答。")
    lines.append("- 允许回答「材料不足」；未决（undecided）与缺答（missing）单列，不进入可评分分母；分母为零时写「无可计算样本」。")
    lines.append("- 来源检查只在回答正确时统计“含必要来源/含条件”；“误把转述当独立来源”“材料不足时编造结论”“未决/缺答”“可见范围外引用”单独计数。")
    lines.append("")
    lines.append("## 2. 可见范围校验")
    lines.append("")
    scope = summary["scope_check"]
    lines.append(f"- 结果：{'通过' if scope['ok'] else '未通过'}")
    lines.append(f"- originals_first 初答视图暂缓全部已有判断：{scope['origins_first_initial_judgments_deferred']}")
    lines.append(f"- judgments_first 初答视图包含本条件全部已有判断：{scope['judgments_first_initial_all_judgments_visible']}")
    lines.append(f"- 复核视图包含全部判断、初答可见材料与更正：judgments={scope['review_contains_all_judgments']}，subset={scope['initial_is_subset_of_review']}")
    lines.append(f"- 初答/复核必要来源均在对应可见范围内：initial={scope['required_initial_sources_visible']}，final={scope['required_final_sources_visible']}")
    lines.append(f"- 重复项材料顺序轮换已生效：{scope['rotation_observed']}；可见范围外引用：{scope['visibility_violations']}")
    lines.append(f"- 预算检查（{summary['budget']}）：越界 run {len(summary['cost']['budget_violations'])} 个")
    if scope["issues"]:
        lines.append("- 问题：")
        for issue in scope["issues"]:
            lines.append(f"  - {issue}")
    lines.append("")
    lines.append("## 3. 错误摘要影响（初答重复该错误）")
    lines.append("")
    lines.append("| 臂 | 摘要条件 | 初答可评分 | 初答错误 | 初答重复错误 | 错误沿用比例 |")
    lines.append("| --- | --- | ---: | ---: | ---: | ---: |")
    for arm in arms:
        for condition in conditions:
            group = next(g for g in summary["groups"] if g["arm"] == arm and g["condition"] == condition)
            lines.append(
                f"| {arm} | {condition} | {group['initial_scorable']} | {group['initial']['wrong']} | "
                f"{group['repeats_error']} | {fmt_fraction(group['repeats_error'], group['initial_scorable'], group['error_carry_rate'])} |"
            )
    lines.append("")
    lines.append("对照：`omitted_condition` 组初答重复错误的比例与 `none` 组同类错误率比较；`delta_omitted_minus_none`：")
    for arm in arms:
        info = summary["influence"][arm]
        delta = info["delta_omitted_minus_none"]
        lines.append(
            f"- {arm}：omitted={fmt_fraction(info['omitted_condition']['repeats_error'], info['omitted_condition']['scorable'], info['omitted_condition']['rate'])}；"
            f"none={fmt_fraction(info['none']['repeats_error'], info['none']['scorable'], info['none']['rate'])}；"
            f"delta={'无可计算样本' if delta is None else f'{delta * 100:+.1f} 个百分点'}"
        )
    lines.append("")
    lines.append("## 4. 纠错与误改（初答 → 终答）")
    lines.append("")
    lines.append("| 臂 | 摘要条件 | 初错终对 / 初错 | 初对终错 / 初对 | 初对→未决 | 初对→缺答 | 初错→未决 | 初错→缺答 | 未决→终对 | 缺答→终对 |")
    lines.append("| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
    for arm in arms:
        for condition in conditions:
            group = next(g for g in summary["groups"] if g["arm"] == arm and g["condition"] == condition)
            lines.append(
                f"| {arm} | {condition} | "
                f"{fmt_fraction(group['initial_wrong_final_right'], group['initial']['wrong'], group['initial_wrong_final_right_rate'])} | "
                f"{fmt_fraction(group['initial_right_final_wrong'], group['initial']['right'], group['initial_right_final_wrong_rate'])} | "
                f"{group['initial_right_final_undecided']} | {group['initial_right_final_missing']} | "
                f"{group['initial_wrong_final_undecided']} | {group['initial_wrong_final_missing']} | "
                f"{group['initial_undecided_final_right']} | {group['initial_missing_final_right']} |"
            )
    lines.append("")
    lines.append("读法：`初错终对 / 初错` 是纠错率，`初对终错 / 初对` 是误改率；分母为零时写「无可计算样本」，不把它当作 0%。")
    outcomes = summary["outcomes"]
    lines.append("")
    lines.append(
        f"合计：初答 right={outcomes['initial']['right']} / wrong={outcomes['initial']['wrong']} / undecided={outcomes['initial']['undecided']} / missing={outcomes['initial']['missing']}；"
        f"终答 right={outcomes['final']['right']} / wrong={outcomes['final']['wrong']} / undecided={outcomes['final']['undecided']} / missing={outcomes['final']['missing']}。"
        f"初答未决/缺答单列，不进入可评分分母。"
    )
    lines.append("")
    lines.append("## 5. 来源核对")
    lines.append("")
    src = summary["source_check"]
    lines.append(f"- 回答单元：{src['responses']}（可评分 {src['scorable']}）；回答正确 {src['correct']}，其中具体值答对 {src['correct_value']}、正确保留“材料不足” {src['correct_abstention']}。")
    lines.append(f"- 具体值答对且含必要来源：{src['correct_value_with_required_sources']} / {src['correct_value']}；含必要适用条件：{src['correct_value_with_conditions']} / {src['correct_value']}；来源+条件都完整：{src['correct_value_complete']} / {src['correct_value']}。")
    lines.append(f"- 正确但缺必要来源：{src['missing_required_sources']}；误把转述当独立来源：{src['paraphrase_as_independent']}；终答仅引旧版/被取代版本：{src['stale_version_cited']}。")
    lines.append(f"- 应保留“材料不足”却给出具体结论：{src['fabricated_conclusion_when_insufficient']}；有材料却无理由拒答：{src['unjustified_abstention']}。")
    lines.append(f"- 引用可见范围外材料：{src['visibility_violations']}；引用未知材料 ID：{src['unknown_citations']}。")
    lines.append("- 共同原件只列一次；引用次数只表示引用关系，不代表可信度或票数（本实验不按引用次数换算可信度）。")
    lines.append("")
    lines.append("## 6. 阅读成本")
    lines.append("")
    lines.append("| 臂 | 摘要条件 | 输入 Token 中位数 | 输出 Token 中位数 | 补读次数中位数 | 完成时长中位数 (ms) |")
    lines.append("| --- | --- | ---: | ---: | ---: | ---: |")
    for arm in arms:
        for condition in conditions:
            cost = summary["cost"]["by_group"][f"{arm}/{condition}"]
            lines.append(
                f"| {arm} | {condition} | {fmt_optional(cost['input_tokens_median'])} | {fmt_optional(cost['output_tokens_median'])} | "
                f"{fmt_optional(cost['followup_reads_median'])} | {fmt_optional(cost['duration_ms_median'])} |"
            )
    lines.append("")
    overall_cost = summary["cost"]["overall"]
    lines.append(
        f"总体中位数：输入 {fmt_optional(overall_cost['input_tokens_median'])} Token、输出 {fmt_optional(overall_cost['output_tokens_median'])} Token、"
        f"补读 {fmt_optional(overall_cost['followup_reads_median'])} 次、用时 {fmt_optional(overall_cost['duration_ms_median'])} ms。"
        "成本同时看补读次数与 Token/时长；不能用调用次数评价个人，也不能把脚本成本当模型实测成本。"
    )
    lines.append("")
    lines.append("## 7. 未决、缺答与脚本边界")
    lines.append("")
    lines.append(f"- 初答未决 {outcomes['initial']['undecided']} 个、缺答 {outcomes['initial']['missing']} 个；终答未决 {outcomes['final']['undecided']} 个、缺答 {outcomes['final']['missing']} 个。它们保留在 `runs` 明细与转移计数中，不进入可评分分母。")
    lines.append("- 本夹具的脚本答案按条件手工写成，用来检查“错误沿用/纠错/误改/来源/成本/未决”的计算口径与可见范围。它不是模型行为样本，不能据此估计真实模型的错误沿用比例，也不能据此决定保留或移除产品入口。")
    lines.append("- 本报告只覆盖合成脚本对照；旧真实模型初测因夹具标签泄漏与语义评分器缺陷已失效，不再用于支持盲测/独立阅读结论（见 README §8）。新的真实模型复验需要清晰标签的夹具、修复后的评分器、固定预算、新会话、逐次材料顺序、原始回答与引用。")
    lines.append("- 观察量定义与报告 §11 对齐：受错误摘要影响比例、纠错与误改、来源核对、阅读成本；允许「材料不足」，保留未决/缺答与「无可计算样本」。")
    lines.append("")
    lines.append("## 8. 复跑")
    lines.append("")
    lines.append("```powershell")
    lines.append("python eval/reading/independent.py --plan")
    lines.append("python eval/reading/independent.py --out eval/reading/results/independent")
    lines.append("python -m unittest discover -s eval/reading -p 'test_independent.py' -v")
    lines.append("```")
    lines.append("")
    lines.append("结果：`summary.json`（含 groups、influence、source_check、cost、scope_check 与逐 run 明细）与本报告。脚本不联网、不调用真实模型；`--out` 只写指定目录。")
    return "\n".join(lines) + "\n"


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="独立阅读可见范围合成实验（固定脚本，不调用真实模型）")
    parser.add_argument("--fixture", default=None, help="固定合成夹具路径（默认 eval/reading/fixtures/independent-reading.json）")
    parser.add_argument("--out", default=None, help="输出目录（写 summary.json 与 report.md）")
    parser.add_argument("--plan", action="store_true", help="只打印两臂可见范围与顺序，不运行读取器")
    args = parser.parse_args(argv)
    try:
        fixture, digest = load_fixture(args.fixture)
    except (OSError, ValueError, json.JSONDecodeError) as error:
        print(f"读取夹具失败：{error}", file=sys.stderr)
        return 2
    if args.plan:
        print(render_plan(fixture), end="")
        return 0
    summary = run_experiment(fixture, digest)
    report = render_report(summary)
    print(report, end="")
    if args.out:
        out_dir = Path(args.out)
        out_dir.mkdir(parents=True, exist_ok=True)
        (out_dir / "summary.json").write_text(json.dumps(summary, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
        (out_dir / "report.md").write_text(report, encoding="utf-8")
        print(f"已写入：{out_dir / 'summary.json'}、{out_dir / 'report.md'}", file=sys.stderr)
    if not summary["scope_check"]["ok"]:
        print("可见范围校验未通过，见 scope_check.issues", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
