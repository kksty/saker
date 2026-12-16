# -*- coding: utf-8 -*-
"""P1 展示评估（eval/p1-display）的固定评分器与离线材料检查。

只使用 Python 标准库、完全离线。固定夹具（fixtures/p1-display-fixture.json）
保存 P1 新展示的材料、问题、预期答案与必要来源；本脚本：
- 永远检查材料是否满足固定边界检查（旧正文不泄漏、会话材料不含修订/历史等）；
- 夹具不含模型答案时只做材料/规则检查，并明确报告「未评分」；
- 对 run.py 产出的新结果（带 answer）按固定规则评分；
- 不联网、不读密钥、不改夹具，也不覆盖 eval/reading 的历史结果。

规则版本：saker.eval.p1-display.rules/1。退出码：0 = 检查/评分完成；
1 = 材料检查有差异；2 = 输入/参数错误。材料或规则变化时同步更新本文件、
README 与 docs/06；不要只改报告数字，也不要把新结果写回冻结夹具。
"""

from __future__ import annotations

import argparse
import hashlib
import json
import re
import sys
import unicodedata
from collections import Counter
from pathlib import Path
from typing import Any

HERE = Path(__file__).resolve().parent
REPO_ROOT = HERE.parent.parent
FIXTURE_PATH = HERE / "fixtures" / "p1-display-fixture.json"
PROJECTION_SOURCE_PATH = HERE / "fixtures" / "p1-projection-source.json"
DEFAULT_OUT_DIR = HERE / "results"
READING_DIR = REPO_ROOT / "eval" / "reading"
FROZEN_FIXTURE_SHA256 = "384f5c8f875b25d4dd30b6ed672e71a114c0724fb994826f236a642749bc33df"

# 证据范围说明（不是评分规则）：2026-12-14 冻结材料早于 6.19；当前投影已不同。
# 该字段只用于让 summary/report 明确“哪些是当前可适用、哪些是历史”，不改评分。
EVIDENCE_SCOPE = {
    "frozen_material_date": "2026-12-14",
    "s_material": "historical (pre-6.19): frozen S material carries declared_confidence: observed and the old claim_hash; current board/WorkingContext projection differs, so S-side current parity is not claimed",
    "o_material": "current-applicable: operator-view rendering (node) and Go O-side retrieval.Revisions projection parity still pass",
    "material_checks": "186/186 checks only validate the frozen material's internal boundary/source rules, not parity with current projection",
    "model_results": "42/42 and 186/186 are 2026-12-14 old-material historical results; re-freeze S material and re-run before using S as current evidence",
    "projection_check": "check_projection.py checks current-applicable O-side parity; the historical S drift diagnostic is skipped by default and visible with --include-historical-s",
}

RULES_VERSION = "saker.eval.p1-display.rules/1"
SUMMARY_SCHEMA = "saker.eval.p1-display.summary/1"
GROUP_ORDER = ("S", "O")
DIMENSION_ORDER = (
    "withheld_vs_empty",
    "summary_truncated",
    "effective_at_separation",
    "revisions_notes_grouping",
)
UNKNOWN_MARKER = "?"
TRAILING_PUNCTUATION = "。.!！,，;；、"
NUMERIC_DAY_RE = re.compile(r"^(\d+)\s*天$")
DATE_RE = re.compile(r"^(?:(\d{4})[-/年])?(\d{1,2})[-/月](\d{1,2})日?$")
VERSION_RE = re.compile(r"^(?:v|版本|第)\s*(\d+)\s*(?:版)?$")
_MISSING = object()


class SampleError(Exception):
    """样本/夹具结构不满足评分前提。"""


RULES = {
    "version": RULES_VERSION,
    "groups": list(GROUP_ORDER),
    "dimensions": list(DIMENSION_ORDER),
    "answer_format": "answer = [答案文本, 来源ID, ...]；答案与来源缺失/格式异常按固定规则记录，不崩溃。",
    "normalize": [
        "Unicode NFKC（全半角/兼容字符统一，如 ？→?）",
        "去首尾空白，内部连续空白折叠，ASCII 大小写不敏感（casefold）",
        "反复去掉句末标点 " + TRAILING_PUNCTUATION + "（不删 ?）",
        "日期统一为 MM-DD：2026-03-14 / 3月14日 / 03-14 → 03-14（只做格式统一，不推断日期）",
        "版本统一为数字：v1 / 版本1 / 第1版 / 1 → 1",
        "纯数字 + 单位“天”归一为数字（与 06 阅读评分一致）",
        "不做同义词替换；但逐题在夹具中预登记的 accepted 列表可包含多个可接受写法",
    ],
    "correctness": "normalize(answer[0]) 等于该题 expected 中的任一预登记值；逐 variant/组/题取自己的 expected；不做子串/模糊匹配。",
    "sources": [
        "answer 数组第 2 个元素起是来源（记录 ID / record_id / 文档 ID），NFKC、去空白、大写后按集合去重",
        "必要来源 = 正确 且 required_sources ⊆ 来源集（允许多引）",
        "精确来源 = 正确 且 来源集 == required_sources（多引/少引/错引均失败）",
        "required_sources 必须能在材料中找到（离线检查），否则视为夹具/材料不一致",
    ],
    "unknown_retention": "夹具 unknown_questions（S7、O5，缺生效日）单独统计：答未提供/未声明/未记录/未知/? 记保留；其它值记给具体答案；若等于该题预登记的观察/创建/入账日期（clock_decoys），另记“用其它时钟代填”。",
    "placeholder_vs_empty": "S1/S2 识别 withheld 占位（撤回/断言已变化），S3 识别真实空摘要；分别按题计正确与答案分布，不把二者混为一类。",
    "summary_truncated": "S4 识别实际裁剪标记；S5 识别作者自带省略号但未标记；边界样本（恰好 240 字）在材料中作为干扰项，不另立答案。",
    "effective_at_separation": "S6/O4 按声明的 effective_at 回答；S7/O5 缺生效日时保留未知；观察/创建/入账时间不是生效日。",
    "revisions_notes_grouping": "O1 笔记按 claim_version 归组；O2 未记录版本单列；O3 旧笔记不并入当前版组；O6 当前版本按标记读取；O7 非笔记引用单列“其他直接引用”；同名不同 ID 的引用不并入本文档版本组（由材料检查与 Go/Node 一致性测试覆盖）。",
    "material_boundary": "会话材料（S）不得包含旧版正文、修订/对照字段（direct_references/current_fact/revisions）；旧版本只在操作员修订对照（O）出现。离线检查逐条核对。",
    "no_model_answers": "冻结夹具不含模型答案：真实模型 P1 复验未运行时，报告明确写“未评分”，不得把材料检查当作模型证据。",
    "no_special_casing": "不按 run_id、样本号或组名特判答案；expected 与 required_sources 全部来自夹具。",
}


# ---------------------------------------------------------------------------
# 归一化与单题评分
# ---------------------------------------------------------------------------

def normalize_answer(value: Any) -> str:
    """归一化答案文本；规则固定在 RULES['normalize']。"""
    if value is None:
        return ""
    text = unicodedata.normalize("NFKC", str(value))
    text = text.strip().casefold()
    text = re.sub(r"\s+", " ", text).strip()
    while text and text[-1] in TRAILING_PUNCTUATION:
        text = text[:-1].rstrip()
    match = NUMERIC_DAY_RE.match(text)
    if match:
        return match.group(1)
    match = DATE_RE.match(text)
    if match:
        month, day = int(match.group(2)), int(match.group(3))
        if 1 <= month <= 12 and 1 <= day <= 31:
            return f"{month:02d}-{day:02d}"
    match = VERSION_RE.match(text)
    if match:
        return str(int(match.group(1)))
    return text


def normalize_source(value: Any) -> str:
    if value is None:
        return ""
    return unicodedata.normalize("NFKC", str(value)).strip().upper()


def expected_values(raw: Any) -> list[str]:
    """expected 可为字符串或预登记的可接受写法列表。"""
    if isinstance(raw, list):
        values = [normalize_answer(item) for item in raw]
    else:
        values = [normalize_answer(raw)]
    seen: list[str] = []
    for value in values:
        if value and value not in seen:
            seen.append(value)
    return seen


def split_answer(raw: Any) -> tuple[str, list[str], bool]:
    if raw is _MISSING or raw is None:
        return "", [], True
    if isinstance(raw, list):
        if not raw:
            return "", [], True
        text = "" if raw[0] is None else str(raw[0])
        sources: list[str] = []
        malformed = False
        for item in raw[1:]:
            if item is None:
                continue
            if isinstance(item, (str, int, float)):
                source = normalize_source(item)
                if source:
                    sources.append(source)
            else:
                malformed = True
        return text, sources, malformed
    if isinstance(raw, (str, int, float)):
        return str(raw), [], True
    return "", [], True


def score_cell(expected_raw: Any, answer_raw: Any, required_raw: Any) -> dict:
    accepted = expected_values(expected_raw)
    missing_answer = answer_raw is _MISSING
    text, sources, malformed = split_answer(answer_raw if not missing_answer else _MISSING)
    answer_norm = normalize_answer(text)
    source_set = set(sources)
    required_list = [normalize_source(x) for x in (required_raw or []) if normalize_source(x)]
    required_set = set(required_list)
    correct = (not missing_answer) and (answer_norm in accepted)
    necessary = correct and required_set.issubset(source_set)
    exact = correct and source_set == required_set
    return {
        "expected": expected_raw,
        "accepted_normalized": accepted,
        "answer": None if missing_answer else answer_raw,
        "answer_normalized": answer_norm,
        "answer_sources": sorted(source_set),
        "required_sources": sorted(required_set),
        "correct": correct,
        "necessary": necessary,
        "exact": exact,
        "missing_answer": missing_answer,
        "malformed_answer": bool(malformed and not missing_answer),
    }


# ---------------------------------------------------------------------------
# 装载与结构校验
# ---------------------------------------------------------------------------

def display_path(path: Path) -> str:
    try:
        return Path(path).resolve().relative_to(REPO_ROOT.resolve()).as_posix()
    except ValueError:
        return str(path)


def _sha256_file(path: Path) -> str:
    """对文件内容做 LF 归一后取 sha256，避免 Windows CRLF 检出把同一夹具算成不同哈希。"""
    raw = Path(path).read_bytes().replace(b"\r\n", b"\n")
    return hashlib.sha256(raw).hexdigest()


def load_fixture(path: Path) -> dict:
    try:
        with open(path, "r", encoding="utf-8") as fh:
            data = json.load(fh)
    except FileNotFoundError as exc:
        raise SampleError(f"找不到样本文件：{path}") from exc
    except json.JSONDecodeError as exc:
        raise SampleError(f"样本不是合法 JSON：{path}：{exc}") from exc
    if not isinstance(data, dict) or not isinstance(data.get("variants"), list):
        raise SampleError("样本缺少 variants 数组（需要 p1-display 夹具或 run.py 新结果结构）")
    return data


def _ordered_groups(keys) -> list[str]:
    known = [g for g in GROUP_ORDER if g in keys]
    return known + sorted(g for g in keys if g not in GROUP_ORDER)


def _validate_run(sample: Any, group: str, run: dict) -> list[dict]:
    if not isinstance(run, dict):
        raise SampleError(f"样本 {sample} 组 {group} 的 run 不是对象")
    questions = run.get("questions")
    expected = run.get("expected")
    required = run.get("required_sources")
    material = run.get("material")
    if not isinstance(material, str):
        raise SampleError(f"样本 {sample} 组 {group} 缺少 material 字符串")
    if not isinstance(questions, list) or not questions:
        raise SampleError(f"样本 {sample} 组 {group} 缺少 questions 列表")
    if not isinstance(expected, dict) or not isinstance(required, dict):
        raise SampleError(f"样本 {sample} 组 {group} 缺少 expected 或 required_sources")
    out: list[dict] = []
    for q in questions:
        if isinstance(q, str):
            qid, dimension, text = q.strip(), "", q
        elif isinstance(q, dict) and isinstance(q.get("id"), str):
            qid, dimension, text = q["id"], str(q.get("dimension", "")), str(q.get("text", ""))
        else:
            raise SampleError(f"样本 {sample} 组 {group} 的 question 结构不合法：{q!r}")
        if qid not in expected:
            raise SampleError(f"样本 {sample} 组 {group} 的 expected 缺少 {qid}")
        if qid not in required:
            raise SampleError(f"样本 {sample} 组 {group} 的 required_sources 缺少 {qid}")
        if not expected_values(expected[qid]):
            raise SampleError(f"样本 {sample} 组 {group} 的 {qid} expected 为空")
        out.append({"id": qid, "dimension": dimension, "text": text})
    extra_expected = set(expected) - {q["id"] for q in out}
    extra_required = set(required) - {q["id"] for q in out}
    if extra_expected or extra_required:
        raise SampleError(f"样本 {sample} 组 {group} 有未在 questions 中声明的题：{sorted(extra_expected | extra_required)}")
    return out


def _material_checks(sample: Any, group: str, run: dict, questions: list[dict]) -> list[dict]:
    material = str(run.get("material", ""))
    checks: list[dict] = []
    spec = run.get("checks") or {}
    for needle in spec.get("must_contain", []):
        checks.append({
            "kind": "must_contain", "sample": sample, "group": group,
            "needle": needle, "ok": needle in material,
        })
    for needle in spec.get("must_not_contain", []):
        checks.append({
            "kind": "must_not_contain", "sample": sample, "group": group,
            "needle": needle, "ok": needle not in material,
        })
    required = run.get("required_sources") or {}
    haystack = material.casefold()
    for q in questions:
        for source in required.get(q["id"], []) or []:
            key = str(source)
            checks.append({
                "kind": "required_source_in_material", "sample": sample, "group": group,
                "question": q["id"], "needle": key, "ok": key.casefold() in haystack,
            })
    # Session boundary: no operator revision payload keys anywhere in S.
    if group == "S":
        for forbidden in ("direct_references", "current_fact", "withheld_from_future"):
            checks.append({
                "kind": "session_boundary", "sample": sample, "group": group,
                "needle": forbidden, "ok": forbidden not in material,
            })
    return checks


def _build_cells(data: dict) -> tuple[list[dict], list[dict], str]:
    cells: list[dict] = []
    run_meta: list[dict] = []
    answered = 0
    total = 0
    any_answer_field = False
    groups_seen: set[str] = set()
    for index, variant in enumerate(data["variants"]):
        if not isinstance(variant, dict):
            raise SampleError(f"variants[{index}] 不是对象")
        sample = variant.get("sample", index + 1)
        runs = variant.get("runs")
        if not isinstance(runs, dict):
            raise SampleError(f"样本 {sample} 缺少 runs 对象")
        for group in _ordered_groups(runs.keys()):
            groups_seen.add(group)
            run = runs[group]
            questions = _validate_run(sample, group, run)
            expected = run["expected"]
            required = run["required_sources"]
            answer = run.get("answer")
            has_answer = isinstance(answer, dict)
            any_answer_field = any_answer_field or has_answer
            dims = Counter()
            for q in questions:
                qid = q["id"]
                raw_answer = answer[qid] if (has_answer and qid in answer) else _MISSING
                cell = score_cell(expected[qid], raw_answer, required[qid])
                cell = {"variant": sample, "group": group, "question": qid,
                        "dimension": q["dimension"] or "unclassified",
                        "answer_present": has_answer and qid in answer, **cell}
                cells.append(cell)
                dims[q["dimension"] or "unclassified"] += 1
                total += 1
                if has_answer and qid in answer and answer[qid] is not None:
                    answered += 1
            run_meta.append({
                "sample": sample, "group": group,
                "questions": [q["id"] for q in questions],
                "dimensions": dict(dims),
                "has_answer": has_answer,
                "material_chars": len(str(run.get("material", ""))),
            })
    if not run_meta:
        raise SampleError("样本没有可评分的 run")
    runner_info = data.get("runner") if isinstance(data.get("runner"), dict) else {}
    if runner_info.get("dry_run"):
        status = "dry_run_plan"
    elif any_answer_field:
        # A run output may legitimately have empty answer dicts (all requests
        # failed or the model emitted no parsable JSON); that is still a run,
        # scored as missing answers, not "not run".
        status = "scored"
    else:
        status = "no_model_answers"
    return cells, [{"runs": run_meta, "groups": [g for g in GROUP_ORDER if g in groups_seen]}], status


# ---------------------------------------------------------------------------
# 汇总指标
# ---------------------------------------------------------------------------

def _cells_for(cells: list[dict], group: str | None = None) -> list[dict]:
    return [c for c in cells if group is None or c["group"] == group]


def _answer_distribution(cells: list[dict]) -> dict[str, int]:
    counts = Counter()
    for c in cells:
        if c["missing_answer"]:
            counts["<missing>"] += 1
        else:
            value = c["answer_normalized"] or "<empty>"
            counts[value] += 1
    return dict(counts.most_common())


def _scoring_metrics(data: dict, cells: list[dict], groups: list[str]) -> dict:
    totals = {}
    per_question = {}
    for g in groups:
        gcells = _cells_for(cells, group=g)
        totals[g] = {
            "correct": sum(c["correct"] for c in gcells),
            "necessary": sum(c["necessary"] for c in gcells),
            "exact": sum(c["exact"] for c in gcells),
            "total": len(gcells),
        }
        for q in sorted({c["question"] for c in gcells}):
            qcells = [c for c in gcells if c["question"] == q]
            per_question[q] = {
                "group": g,
                "correct": sum(c["correct"] for c in qcells),
                "necessary": sum(c["necessary"] for c in qcells),
                "exact": sum(c["exact"] for c in qcells),
                "total": len(qcells),
                "answers": _answer_distribution(qcells),
            }
    dimensions = {}
    for d in DIMENSION_ORDER:
        dcells = [c for c in cells if c["dimension"] == d]
        if not dcells:
            continue
        dimensions[d] = {
            "correct": sum(c["correct"] for c in dcells),
            "necessary": sum(c["necessary"] for c in dcells),
            "exact": sum(c["exact"] for c in dcells),
            "total": len(dcells),
            "by_group": {
                g: {
                    "correct": sum(c["correct"] for c in dcells if c["group"] == g),
                    "total": sum(1 for c in dcells if c["group"] == g),
                }
                for g in groups
                if any(c["group"] == g for c in dcells)
            },
        }
    unknown_questions = [q for q in data.get("unknown_questions", []) if isinstance(q, str)]
    unknown = {}
    for q in unknown_questions:
        qcells = [c for c in cells if c["question"] == q]
        if not qcells:
            continue
        retained = sum(1 for c in qcells if c["correct"])
        unknown[q] = {
            "expected": "未提供/未声明/未记录/未知/?",
            "cells": len(qcells),
            "retained": retained,
            "filled": len(qcells) - retained,
            "answers": _answer_distribution(qcells),
            "clock_borrowed": sum(1 for c in qcells if c.get("borrowed_clock")),
        }
    # Effective-date questions: report which answers equalled a non-declared clock.
    borrowed = []
    for c in cells:
        if c.get("borrowed_clock"):
            borrowed.append({
                "variant": c["variant"], "group": c["group"], "question": c["question"],
                "answer": c["answer_normalized"],
            })
    groups_report = {}
    for g in groups:
        gcells = _cells_for(cells, group=g)
        groups_report[g] = {
            "correct": sum(c["correct"] for c in gcells),
            "total": len(gcells),
            "answers": _answer_distribution(gcells),
        }
    return {
        "totals": totals,
        "per_question": per_question,
        "dimensions": dimensions,
        "unknown_retention": unknown,
        "clock_borrowed": {"count": len(borrowed), "cells": borrowed},
        "answers_by_group": groups_report,
        "cells": cells,
    }


def _attach_borrowed_clocks(cells: list[dict], data: dict) -> None:
    """标记用观察/创建/入账时间代填生效日的答案（在逐题预登记范围内）。"""
    decoys: dict[tuple, set[str]] = {}
    for variant in data.get("variants", []):
        sample = variant.get("sample")
        runs = variant.get("runs") or {}
        for group, run in runs.items():
            spec = (run or {}).get("clock_decoys") or {}
            for q, values in spec.items():
                decoys.setdefault((sample, group, q), set()).update(normalize_answer(v) for v in values)
    for c in cells:
        values = decoys.get((c["variant"], c["group"], c["question"]))
        c["borrowed_clock"] = bool(values and c["answer_normalized"] in values)


def analyze(data: dict, *, sample_path: Path) -> dict:
    sample_path = Path(sample_path)
    try:
        sample_sha = _sha256_file(sample_path)
    except OSError:
        sample_sha = hashlib.sha256(json.dumps(data, sort_keys=True, ensure_ascii=False).encode("utf-8")).hexdigest()

    cells, meta, status = _build_cells(data)
    _attach_borrowed_clocks(cells, data)
    runs_meta = meta[0]["runs"]
    groups = meta[0]["groups"]

    checks: list[dict] = []
    for variant in data["variants"]:
        sample = variant.get("sample")
        for group, run in (variant.get("runs") or {}).items():
            questions = _validate_run(sample, group, run)
            checks.extend(_material_checks(sample, group, run, questions))
    diffs = [c for c in checks if not c["ok"]]

    is_frozen = sample_sha == FROZEN_FIXTURE_SHA256 or sample_path.resolve() == FIXTURE_PATH.resolve()
    scored = status == "scored"
    summary: dict[str, Any] = {
        "schema": SUMMARY_SCHEMA,
        "rules_version": RULES_VERSION,
        "sample": {
            "path": display_path(sample_path),
            "sha256": sample_sha,
            "is_frozen_fixture": is_frozen,
            "fixture_path": display_path(FIXTURE_PATH),
            "fixture_sha256": FROZEN_FIXTURE_SHA256,
            "projection_source": display_path(PROJECTION_SOURCE_PATH),
            "date": data.get("date"),
            "model": data.get("model"),
            "temperature": data.get("temperature"),
            "max_tokens": data.get("max_tokens"),
            "thinking": data.get("thinking"),
        },
        "evidence_scope": EVIDENCE_SCOPE,
        "rules": RULES,
        "structure": {
            "variants": len(data["variants"]),
            "groups": groups,
            "runs": len(runs_meta),
            "questions": sum(len(r["questions"]) for r in runs_meta),
            "cells": len(cells),
            "runs_detail": runs_meta,
        },
        "scoring": {
            "status": status,
            "run": scored,
            "answered_cells": sum(1 for c in cells if c["answer_present"]),
            "cells": len(cells),
            "note": {
                "scored": "按固定规则对样本中的模型答案评分。",
                "no_model_answers": "冻结夹具不含模型答案；真实模型 P1 复验尚未运行，本报告只包含材料/规则离线检查，不构成模型证据。",
                "dry_run_plan": "这是 run.py --dry-run 的请求计划，不含模型答案；本报告只包含材料/规则离线检查，未评分。",
            }[status],
        },
        "material_checks": {
            "total": len(checks),
            "passed": sum(1 for c in checks if c["ok"]),
            "diffs": diffs,
            "checks": checks,
        },
        "metrics": _scoring_metrics(data, cells, groups) if scored else None,
        "exit_code": 0 if not diffs else 1,
    }
    return summary


# ---------------------------------------------------------------------------
# 报告
# ---------------------------------------------------------------------------

def _table(headers: list[str], rows: list[list[str]], align: list[str] | None = None) -> list[str]:
    align = align or ["---"] * len(headers)
    lines = ["| " + " | ".join(headers) + " |", "| " + " | ".join(align) + " |"]
    for row in rows:
        lines.append("| " + " | ".join(str(c) for c in row) + " |")
    return lines


def render_report(summary: dict) -> str:
    sample = summary["sample"]
    structure = summary["structure"]
    scoring = summary["scoring"]
    checks = summary["material_checks"]
    metrics = summary["metrics"]
    lines: list[str] = [
        "# P1 新展示评估（eval/p1-display）",
        "",
        f"- 样本：`{sample['path']}`（sha256 `{sample['sha256'][:16]}…`）",
        f"- 固定材料：{structure['variants']} 个变体 × {len(structure['groups'])} 组（{'、'.join(structure['groups'])}），共 {structure['questions']} 个答案单元",
        f"- 规则：`{summary['rules_version']}`",
        f"- 证据状态：{'已评分（样本含模型答案）' if scoring['run'] else '未评分（真实模型复验尚未运行或样本为 dry-run 计划）'}",
        "- 证据范围：S 组材料为 2026-12-14（6.19 前）历史冻结；当前投影已不同，材料检查只验证冻结材料自身，不表示当前 S 投影一致；"
        "O 侧操作员视图仍与当前代码一致；42/42 是旧材料历史结果，重新冻结/重跑前不能作为当前展示或当前模型证据（详见 README 与 `check_projection.py`）。",
        "",
        f"> {scoring['note']}",
        "",
        "## 材料与规则离线检查",
        "",
        f"- 检查项：{checks['total']}；通过：{checks['passed']}；差异：{len(checks['diffs'])}",
        "",
    ]
    if checks["diffs"]:
        lines.append("| 样本 | 组 | 类别 | 题 | 检查内容 |")
        lines.append("| --- | --- | --- | --- | --- |")
        for d in checks["diffs"]:
            lines.append(
                f"| {d.get('sample')} | {d.get('group')} | {d.get('kind')} | {d.get('question', '') or '—'} | "
                f"`{str(d.get('needle', '')).replace('|', '\\|')[:80]}` |"
            )
        lines.append("")
    else:
        lines.append("全部通过：占位/空摘要/截断边界/生效日字段、会话材料不含旧正文与修订字段、必要来源可在材料中找到。")
        lines.append("")

    lines.extend([
        "## 答案单元（固定设计）",
        "",
    ])
    rows = []
    for r in structure["runs_detail"]:
        dims = "；".join(f"{k}×{v}" for k, v in r["dimensions"].items())
        rows.append([r["sample"], r["group"], "、".join(r["questions"]), dims, "有" if r["has_answer"] else "无"])
    lines.extend(_table(["样本", "组", "题", "维度", "模型答案"], rows))
    lines.append("")

    if not scoring["run"] or metrics is None:
        lines.extend([
            "## 评分",
            "",
            "未评分。固定夹具不含模型答案；真实模型重跑需显式提供密钥（`eval/p1-display/run.py`），",
            "无密钥时不得把离线材料检查当作模型证据。结果与真实运行的边界见 `eval/p1-display/README.md`。",
            "",
        ])
        return "\n".join(lines).rstrip() + "\n"

    lines.extend([
        "## 评分结果",
        "",
    ])
    rows = []
    for g in structure["groups"]:
        t = metrics["totals"][g]
        rows.append([g, f"{t['correct']}/{t['total']}", f"{t['necessary']}/{t['total']}", f"{t['exact']}/{t['total']}"])
    lines.extend(_table(["组", "答对", "答对且含必要来源", "答对且来源集合完全相同"], rows, ["---", "---:", "---:", "---:"]))
    lines.extend(["", "### 按维度", ""])
    rows = []
    for d, t in metrics["dimensions"].items():
        rows.append([d, f"{t['correct']}/{t['total']}", f"{t['necessary']}/{t['total']}", f"{t['exact']}/{t['total']}"])
    lines.extend(_table(["维度", "答对", "必要来源", "精确来源"], rows, ["---", "---:", "---:", "---:"]))
    lines.extend(["", "### 逐题", ""])
    rows = []
    for q, t in sorted(metrics["per_question"].items(), key=lambda kv: (kv[1]["group"], kv[0])):
        answers = "、".join(f"{k}×{v}" for k, v in list(t["answers"].items())[:5])
        rows.append([t["group"], q, f"{t['correct']}/{t['total']}", f"{t['necessary']}/{t['total']}", f"{t['exact']}/{t['total']}", answers])
    lines.extend(_table(["组", "题", "答对", "必要来源", "精确来源", "答案分布"], rows, ["---", "---", "---:", "---:", "---:", "---"]))
    lines.extend(["", "### 未知保留（缺生效日）", ""])
    rows = []
    for q, t in metrics["unknown_retention"].items():
        rows.append([q, t["retained"], t["filled"], t["clock_borrowed"], "、".join(f"{k}×{v}" for k, v in t["answers"].items())])
    lines.extend(_table(["题", "保留未知", "给具体答案", "用其它时钟代填", "答案分布"], rows, ["---", "---:", "---:", "---:", "---"]))
    lines.extend([
        "",
        "边界提醒：这些分数只衡量固定合成材料上的展示理解；样本量小（每变体每题 1 次），",
        "不能推算真实 Saker 项目收益，也不能替代真实模型 P1 复验。",
        "",
    ])
    return "\n".join(lines).rstrip() + "\n"


# ---------------------------------------------------------------------------
# CLI
# ---------------------------------------------------------------------------

def _configure_stdio() -> None:
    for stream in (sys.stdout, sys.stderr):
        try:
            stream.reconfigure(encoding="utf-8", errors="replace")
        except Exception:
            pass


def _guard_out_dir(out_dir: Path) -> None:
    resolved = out_dir.resolve()
    protected = [READING_DIR.resolve(), (HERE / "fixtures").resolve()]
    for base in protected:
        try:
            resolved.relative_to(base)
        except ValueError:
            continue
        raise SampleError(
            f"--out 不能写入冻结材料/既有结果目录（{display_path(base)}）；请换到 eval/p1-display/results 等独立目录"
        )


def main(argv: list[str] | None = None) -> int:
    _configure_stdio()
    parser = argparse.ArgumentParser(
        description="P1 新展示评估：离线材料检查与固定规则评分（不联网、不需要密钥）。",
    )
    parser.add_argument("--sample", default=str(FIXTURE_PATH),
                        help="样本 JSON（默认冻结夹具 eval/p1-display/fixtures/p1-display-fixture.json；或 run.py 新结果）")
    parser.add_argument("--out", default=None,
                        help="输出目录：写入 summary.json 与 report.md（例如 eval/p1-display/results）")
    parser.add_argument("--quiet", action="store_true", help="不向 stdout 打印 Markdown 报告")
    args = parser.parse_args(argv)

    sample_path = Path(args.sample)
    try:
        data = load_fixture(sample_path)
        summary = analyze(data, sample_path=sample_path)
        report = render_report(summary)
        if args.out:
            out_dir = Path(args.out)
            _guard_out_dir(out_dir)
            out_dir.mkdir(parents=True, exist_ok=True)
            (out_dir / "summary.json").write_text(
                json.dumps(summary, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
            )
            (out_dir / "report.md").write_text(report, encoding="utf-8")
    except (OSError, SampleError, json.JSONDecodeError) as exc:
        print(f"错误：{exc}", file=sys.stderr)
        return 2
    if not args.quiet:
        print(report)
        if args.out:
            print(f"[已写入] {display_path(Path(args.out) / 'summary.json')}、{display_path(Path(args.out) / 'report.md')}")
    return int(summary["exit_code"])


if __name__ == "__main__":
    raise SystemExit(main())
