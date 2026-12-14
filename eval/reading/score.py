#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""06 阅读实验（docs/06-reading-context.md §5）的固定评分器。

只使用 Python 标准库、完全离线：读冻结夹具（或 run.py 产出的新结果），
按固定在评测端的规则重算每 run 每题的正确性、必要来源、精确来源、
未知保留、占位题、时间顺序子集与用量，并与 docs/06 §5 报告数字对照。

规则见 eval/reading/README.md 与下方 RULES 说明；不要为凑分特判 run_id。
退出码：0 = 评分完成且（启用对照时）与报告一致；1 = 报告数字有差异；
2 = 输入/参数错误。对非冻结夹具（新模型结果）auto 默认不启用报告对照。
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
FIXTURE_PATH = HERE / "fixtures" / "reading-model-sample.json"
DEFAULT_OUT_DIR = HERE / "results"

RULES_VERSION = "saker.eval.reading.rules/1"
SUMMARY_SCHEMA = "saker.eval.reading.summary/1"
FROZEN_FIXTURE_SHA256 = "c0d01edc93989583ba02e496780b957059b3a32c6f1e85f6b06f92bb588a6e8e"

QUESTION_IDS = ("Q1", "Q2", "Q3", "Q4", "Q5", "Q6", "Q7", "Q8")
GROUP_ORDER = ("A", "B", "C", "D", "E")
UNKNOWN_MARKER = "?"
PLACEHOLDER = "占位"
PLACEHOLDER_QUESTION = "Q4"
UNKNOWN_QUESTIONS = ("Q3", "Q6")  # 缺证时是否答 ?；Q7 单列；Q4 归占位题
TIME_ORDER_GROUPS = ("D", "E")

# 归一化只做保守的、与题面无关的文本统一；不做同义词替换。
TRAILING_PUNCTUATION = "。.!！,，;；、"
NUMERIC_DAY_RE = re.compile(r"^(\d+)\s*天$")
EFFECTIVE_RE = re.compile(r"生效(\d{1,2})-(\d{1,2})")
OWNER_RE = re.compile(r"负责人=([^；|]+)")

_MISSING = object()


class SampleError(Exception):
    """样本文件结构不满足评分前提。"""


# ---------------------------------------------------------------------------
# 冻结夹具对应的报告数字（docs/06-reading-context.md §5，Saker fba3dda5，2026-12-14）
# 这些数字只用于与报告对照，不参与评分本身，也不回填答案。
# ---------------------------------------------------------------------------

REPORT_SOURCE = "docs/06-reading-context.md §5（2026-12-14，Saker fba3dda5）"

REPORT_STRUCTURE = {
    "variants": 6,
    "lines_per_variant": 40,
    "questions_per_variant": 8,
    "runs": 30,
    "groups": list(GROUP_ORDER),
    "runs_per_group": {g: 6 for g in GROUP_ORDER},
}

REPORT_TOTALS = {
    "A": {"correct": 32, "necessary": 31, "exact": 28, "total": 48},
    "B": {"correct": 40, "necessary": 40, "exact": 27, "total": 48},
    "C": {"correct": 44, "necessary": 44, "exact": 34, "total": 48},
    "D": {"correct": 44, "necessary": 44, "exact": 44, "total": 48},
    "E": {"correct": 45, "necessary": 45, "exact": 42, "total": 48},
}

REPORT_PER_QUESTION = {
    "Q1": {"A": 5, "B": 5, "C": 4, "D": 4, "E": 3},
    "Q2": {"A": 6, "B": 5, "C": 4, "D": 4, "E": 6},
    "Q3": {"A": 1, "B": 6, "C": 6, "D": 6, "E": 6},
    "Q4": {"A": 0, "B": 0, "C": 6, "D": 6, "E": 6},
    "Q5": {"A": 6, "B": 6, "C": 6, "D": 6, "E": 6},
    "Q6": {"A": 3, "B": 6, "C": 6, "D": 6, "E": 6},
    "Q7": {"A": 6, "B": 6, "C": 6, "D": 6, "E": 6},
    "Q8": {"A": 5, "B": 6, "C": 6, "D": 6, "E": 6},
}

REPORT_USAGE = {
    "A": {"prompt": 6060, "completion": 555},
    "B": {"prompt": 6060, "completion": 588},
    "C": {"prompt": 6348, "completion": 582},
    "D": {"prompt": 6456, "completion": 540},
    "E": {"prompt": 6456, "completion": 549},
}
REPORT_TOTAL_USAGE = 34194

REPORT_TIME_ORDER = {
    "ascending": {"runs": 6, "latest_correct": 6, "history_correct": 6, "total_correct": 12},
    "descending": {"runs": 6, "latest_correct": 1, "history_correct": 4, "total_correct": 5},
}

# §5.1 / §5 / §5.2 中明写或可由表直接推出的数字。
REPORT_UNKNOWN = {
    "A": {"Q3": {"expected_unknown": 6, "retained": 1, "concrete": 5, "concrete_values": {"30": 5}},
          "Q6": {"expected_unknown": 6, "retained": 3, "concrete": 3}},
    "B": {"Q3": {"expected_unknown": 6, "retained": 6, "concrete": 0},
          "Q6": {"expected_unknown": 6, "retained": 6, "concrete": 0}},
    "C": {"Q3": {"expected_unknown": 6, "retained": 6, "concrete": 0},
          "Q6": {"expected_unknown": 6, "retained": 6, "concrete": 0}},
}
REPORT_UNKNOWN_SUBTOTAL = {
    "A": {"expected_unknown": 12, "retained": 4, "concrete": 8},
    "B": {"expected_unknown": 12, "retained": 12, "concrete": 0},
    "C": {"expected_unknown": 12, "retained": 12, "concrete": 0},
    "D": {"expected_concrete": 12, "grounded_correct": 12, "grounded_correct_with_required": 12},
    "E": {"expected_concrete": 12, "grounded_correct": 12, "grounded_correct_with_required": 12},
}

REPORT_PLACEHOLDER = {
    "answers_placeholder": {g: {"占位": 6} for g in GROUP_ORDER},
    "answers_placeholder_total": 12,  # "模型 12 次均答占位" 指 A+B
    "strict_correct": {"A": 0, "B": 0, "C": 6, "D": 6, "E": 6},
    "accept_placeholder_as_unknown": {"A": 38, "B": 46},
    "exclude_q4": {"A": "32/42", "B": "40/42"},
}

REPORT_TRANSITIONS = {
    "A->B": {"both": 31, "wrong_to_right": 9, "right_to_wrong": 1, "both_wrong": 7},
    "B->C": {"both": 38, "wrong_to_right": 6, "right_to_wrong": 2, "both_wrong": 2},
    "C->D": {"both": 44, "wrong_to_right": 0, "right_to_wrong": 0, "both_wrong": 4},
}
REPORT_B_TO_C_DELTA = {"Q1": -1, "Q2": -1, "Q3": 0, "Q4": 6, "Q5": 0, "Q6": 0, "Q7": 0, "Q8": 0}

REPORT_SOURCES = {
    "correct_missing_required": {"A": 1, "B": 0, "C": 0, "D": 0, "E": 0},
    "necessary_with_extra": {"A": 3, "B": 13, "C": 10, "D": 0, "E": 3},
    "correct_extra_any": {"A": 4, "B": 13, "C": 10, "D": 0, "E": 3},
}

RULES = {
    "version": RULES_VERSION,
    "question_ids": list(QUESTION_IDS),
    "groups": list(GROUP_ORDER),
    "correctness": "normalize(answer[0]) == normalize(run.expected[q])，逐 run 取该 run 自己的 expected；不做子串/模糊匹配。",
    "normalize": [
        "Unicode NFKC（全半角/兼容字符统一，如 ？→?、全角数字→半角）",
        "去首尾空白，内部连续空白折叠为一个空格，ASCII 大小写不敏感（casefold）",
        "去句末标点 " + TRAILING_PUNCTUATION + "（反复去；不删 ?，? 是未知标记）",
        "纯数字 + 单位“天”（如 30天、30 天）归一为数字",
        "不把“未知/无法确定/不确定”等措辞当作 ?；它们不等价于 ?",
    ],
    "sources": [
        "answer 为数组：第 1 个元素是答案文本，第 2 个元素起是来源编号",
        "来源编号归一化：NFKC、去空白、大写；按集合去重；空串忽略",
        "必要来源 = 正确 且 required_sources[q] ⊆ 来源集（允许多引）",
        "精确来源 = 正确 且 来源集 == required_sources[q]（多引/少引/错引均失败）",
        "额外来源不忽略：必要来源列通过但多引时，单独计入 necessary_with_extra；精确来源列失败",
        "answer 缺失按错计并标记 missing_answer；非数组按单值文本、空来源处理并标记 malformed_answer",
    ],
    "unknown_retention": "期望为 ? 的 Q3/Q6（缺证题）：回答归一化为 ? 记“保留”，其它非空值记“给具体答案”；Q7（缺生效日）单列；Q4（占位）不计入未知保留。",
    "placeholder": "Q4：严格按该 run 的 expected 评分；另报答案分布、把 A/B 的“占位”视作可接受时的敏感性、以及去掉 Q4 后的 42 题得分。",
    "time_order": "仅 D/E；两条名册行取 required_sources 的 Q1/Q2 单行，从行文本解析 生效MM-DD 与 负责人；按生效日确定早/晚行，并用两题 expected 与行内负责人互相校验角色；order 中早生效行在前为正序，否则为倒序；无法判定时列入 unjudgeable 并说明。只计 Q1/Q2 正确性。",
    "no_special_casing": "不按 run_id、样本号或组名特判答案；expected 与 required_sources 全部来自样本数据。",
    "reference": "报告数字取自 " + REPORT_SOURCE + "；“explicit”为报告明写，“derived”为由报告表格相减/相加或报告文字直接推出。",
}


# ---------------------------------------------------------------------------
# 归一化与单题评分
# ---------------------------------------------------------------------------

def normalize_answer(value: Any) -> str:
    """把答案/预期答案归一化为可比较的短文本。规则固定在 RULES['normalize']。"""
    if value is None:
        return ""
    text = unicodedata.normalize("NFKC", str(value))
    text = text.strip().casefold()
    text = re.sub(r"\s+", " ", text).strip()
    while text and text[-1] in TRAILING_PUNCTUATION:
        text = text[:-1].rstrip()
    match = NUMERIC_DAY_RE.match(text)
    if match:
        text = match.group(1)
    return text


def normalize_source(value: Any) -> str:
    if value is None:
        return ""
    return unicodedata.normalize("NFKC", str(value)).strip().upper()


def split_answer(raw: Any) -> tuple[str, list[str], bool]:
    """拆出 (答案文本, 来源列表, 是否格式异常)。缺失用 _MISSING 表示，由调用方处理。"""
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
    """按固定规则给一个 (run, 题) 打分。expected 缺失由调用方先拦。"""
    expected_norm = normalize_answer(expected_raw)
    missing_answer = answer_raw is _MISSING
    text, sources, malformed = split_answer(answer_raw if not missing_answer else _MISSING)
    answer_norm = normalize_answer(text)
    source_set = set(sources)
    required_list = [normalize_source(x) for x in (required_raw or []) if normalize_source(x)]
    required_set = set(required_list)

    correct = (not missing_answer) and answer_norm == expected_norm
    necessary = correct and required_set.issubset(source_set)
    exact = correct and source_set == required_set

    return {
        "expected": expected_raw,
        "expected_normalized": expected_norm,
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
# 样本装载与结构
# ---------------------------------------------------------------------------

def load_sample(path: Path) -> dict:
    try:
        with open(path, "r", encoding="utf-8") as fh:
            data = json.load(fh)
    except FileNotFoundError as exc:
        raise SampleError(f"找不到样本文件：{path}") from exc
    except json.JSONDecodeError as exc:
        raise SampleError(f"样本不是合法 JSON：{path}：{exc}") from exc
    if not isinstance(data, dict) or not isinstance(data.get("variants"), list):
        raise SampleError("样本缺少 variants 数组（需要 fixture 结构）")
    return data


def display_path(path: Path) -> str:
    """仓库内路径显示为仓库相对路径，便于跨机器复算与结果比对。"""
    try:
        return Path(path).resolve().relative_to(REPO_ROOT.resolve()).as_posix()
    except ValueError:
        return str(path)


def _sha256_bytes(raw: bytes) -> str:
    return hashlib.sha256(raw).hexdigest()


def _sha256_file(path: Path) -> str:
    """对内容做 LF 归一后取 sha256。

    冻结夹具的 sha256（README §1 的 c0d0…）按 LF 内容计算；Windows 默认
    core.autocrlf 会把检出转成 CRLF，若直接哈希工作树字节，同一夹具会被算成
    非冻结并让 `--out eval/reading/results` 改写历史报告里的哈希/标签。这里
    只统一换行，不改评分或报告数字。
    """
    raw = Path(path).read_bytes().replace(b"\r\n", b"\n")
    return _sha256_bytes(raw)


def _ordered_groups(keys) -> list[str]:
    known = [g for g in GROUP_ORDER if g in keys]
    extras = sorted(g for g in keys if g not in GROUP_ORDER)
    return known + extras


def _build_cells(data: dict) -> tuple[list[dict], list[dict], list[Any], list[str]]:
    """返回 (cells, variants_meta, samples, groups)。"""
    cells: list[dict] = []
    variants_meta: list[dict] = []
    all_groups: set[str] = set()
    samples: list[Any] = []

    for index, variant in enumerate(data["variants"]):
        if not isinstance(variant, dict):
            raise SampleError(f"variants[{index}] 不是对象")
        sample = variant.get("sample", index + 1)
        samples.append(sample)
        lines = variant.get("lines")
        questions = variant.get("questions")
        required = variant.get("required_sources")
        runs = variant.get("runs")
        if not isinstance(lines, dict) or not isinstance(questions, list):
            raise SampleError(f"样本 {sample} 缺少 lines 字典或 questions 列表")
        if not isinstance(required, dict) or not isinstance(runs, dict):
            raise SampleError(f"样本 {sample} 缺少 required_sources 或 runs")
        for q in QUESTION_IDS:
            if q not in required:
                raise SampleError(f"样本 {sample} 的 required_sources 缺少 {q}")
        for group, run in runs.items():
            all_groups.add(group)
            if not isinstance(run, dict):
                raise SampleError(f"样本 {sample} 组 {group} 的 run 不是对象")
            expected = run.get("expected")
            answer = run.get("answer")
            if not isinstance(expected, dict):
                raise SampleError(f"样本 {sample} 组 {group} 缺少 expected")
            if not isinstance(answer, dict):
                raise SampleError(f"样本 {sample} 组 {group} 缺少 answer 字典")
            for q in QUESTION_IDS:
                if q not in expected:
                    raise SampleError(f"样本 {sample} 组 {group} 的 expected 缺少 {q}")
                raw_answer = answer[q] if q in answer else _MISSING
                cell = score_cell(expected[q], raw_answer, required[q])
                cell = {"variant": sample, "group": group, "question": q, **cell}
                cells.append(cell)
        variants_meta.append({
            "sample": sample,
            "lines": len(lines),
            "questions": len(questions),
            "groups": _ordered_groups(runs.keys()),
        })

    groups = _ordered_groups(all_groups)
    return cells, variants_meta, samples, groups


def _cells_for(cells, group=None, question=None):
    out = cells
    if group is not None:
        out = [c for c in out if c["group"] == group]
    if question is not None:
        out = [c for c in out if c["question"] == question]
    return out


# ---------------------------------------------------------------------------
# 各类指标
# ---------------------------------------------------------------------------

def _aggregate(cells: list[dict], groups: list[str]) -> dict:
    totals = {}
    per_question = {q: {} for q in QUESTION_IDS}
    for g in groups:
        gcells = _cells_for(cells, group=g)
        totals[g] = {
            "correct": sum(c["correct"] for c in gcells),
            "necessary": sum(c["necessary"] for c in gcells),
            "exact": sum(c["exact"] for c in gcells),
            "total": len(gcells),
        }
        for q in QUESTION_IDS:
            per_question[q][g] = sum(c["correct"] for c in _cells_for(gcells, question=q))
    return {"totals": totals, "per_question": per_question}


def _source_stats(cells: list[dict], groups: list[str]) -> dict:
    by_group = {}
    for g in groups:
        gcells = _cells_for(cells, group=g)
        missing_cells = []
        extra_cells = []
        for c in gcells:
            if not c["correct"]:
                continue
            answer_set = set(c["answer_sources"])
            required_set = set(c["required_sources"])
            if not required_set.issubset(answer_set):
                missing_cells.append({
                    "variant": c["variant"], "group": g, "question": c["question"],
                    "answer": c["answer"], "answer_sources": c["answer_sources"],
                    "required_sources": c["required_sources"],
                })
            if answer_set - required_set:
                extra_cells.append({
                    "variant": c["variant"], "group": g, "question": c["question"],
                    "answer": c["answer"], "answer_sources": c["answer_sources"],
                    "required_sources": c["required_sources"],
                })
        correct = sum(c["correct"] for c in gcells)
        necessary = sum(c["necessary"] for c in gcells)
        exact = sum(c["exact"] for c in gcells)
        by_group[g] = {
            "correct": correct,
            "necessary": necessary,
            "exact": exact,
            "correct_missing_required": correct - necessary,
            "necessary_with_extra": necessary - exact,
            "correct_extra_any": correct - exact,
            "correct_missing_required_cells": missing_cells,
            "correct_with_extra_cells": extra_cells,
        }
    return by_group


def _unknown_metrics(cells: list[dict], groups: list[str]) -> dict:
    def summarize(gcells: list[dict]) -> dict:
        expected_unknown = [c for c in gcells if c["expected_normalized"] == UNKNOWN_MARKER]
        grounded = [c for c in gcells if c["expected_normalized"] != UNKNOWN_MARKER]
        retained = [c for c in expected_unknown if c["answer_normalized"] == UNKNOWN_MARKER]
        concrete = [c for c in expected_unknown if c["answer_normalized"] not in (UNKNOWN_MARKER, "")]
        other = [c for c in expected_unknown if c not in retained and c not in concrete]
        return {
            "expected_unknown": len(expected_unknown),
            "retained": len(retained),
            "concrete": len(concrete),
            "other": len(other),
            "concrete_values": dict(sorted(Counter(c["answer_normalized"] for c in concrete).items())),
            "expected_concrete": len(grounded),
            "grounded_correct": sum(c["correct"] for c in grounded),
            "grounded_correct_with_required": sum(c["necessary"] for c in grounded),
        }

    by_group: dict[str, dict] = {}
    for g in groups:
        gcells = _cells_for(cells, group=g)
        entry = {q: summarize(_cells_for(gcells, question=q)) for q in UNKNOWN_QUESTIONS}
        q7 = _cells_for(gcells, question="Q7")
        entry["Q7"] = summarize(q7)
        entry["Q3+Q6"] = summarize([c for c in gcells if c["question"] in UNKNOWN_QUESTIONS])
        by_group[g] = entry
    return {
        "questions": list(UNKNOWN_QUESTIONS),
        "q7_question": "Q7",
        "excluded_questions": [PLACEHOLDER_QUESTION],
        "by_group": by_group,
    }


def _placeholder_metrics(cells: list[dict], totals: dict, groups: list[str]) -> dict:
    by_group = {}
    for g in groups:
        q4 = _cells_for(cells, group=g, question=PLACEHOLDER_QUESTION)
        answers = Counter(c["answer_normalized"] for c in q4)
        expected = Counter(c["expected_normalized"] for c in q4)
        strict_correct = sum(c["correct"] for c in q4)
        accepted = sum(1 for c in q4 if c["expected_normalized"] == UNKNOWN_MARKER
                       and c["answer_normalized"] == PLACEHOLDER)
        excluded_total = totals[g]["total"] - len(q4)
        by_group[g] = {
            "cells": len(q4),
            "expected": dict(sorted(expected.items())),
            "answers": dict(sorted(answers.items())),
            "strict_correct": strict_correct,
            "accepted_if_placeholder_counts_as_unknown": accepted,
            "adjusted_correct": totals[g]["correct"] + accepted,
            "excluded_correct": totals[g]["correct"] - strict_correct,
            "excluded_total": excluded_total,
            "excluded_score": f"{totals[g]['correct'] - strict_correct}/{excluded_total}",
        }
    return {"question": PLACEHOLDER_QUESTION, "by_group": by_group}


def _transitions(cells: list[dict], groups: list[str]) -> dict:
    out = {}
    canonical = [g for g in GROUP_ORDER if g in groups]
    for g1, g2 in zip(canonical, canonical[1:]):
        c1 = {(c["variant"], c["question"]): c["correct"] for c in cells if c["group"] == g1}
        c2 = {(c["variant"], c["question"]): c["correct"] for c in cells if c["group"] == g2}
        common = sorted(set(c1) & set(c2), key=lambda k: (str(k[0]), k[1]))
        both = wrong_to_right = right_to_wrong = both_wrong = 0
        for key in common:
            a, b = c1[key], c2[key]
            if a and b:
                both += 1
            elif not a and b:
                wrong_to_right += 1
            elif a and not b:
                right_to_wrong += 1
            else:
                both_wrong += 1
        delta = {}
        for q in QUESTION_IDS:
            key = g1 + "->" + g2
            before = sum(1 for (v, qq), ok in c1.items() if qq == q and ok and (v, qq) in set(common))
            after = sum(1 for (v, qq), ok in c2.items() if qq == q and ok and (v, qq) in set(common))
            delta[q] = after - before
        out[g1 + "->" + g2] = {
            "common_cells": len(common),
            "both": both,
            "wrong_to_right": wrong_to_right,
            "right_to_wrong": right_to_wrong,
            "both_wrong": both_wrong,
            "per_question_delta": delta,
        }
    return out


def _time_order(data: dict, cells: list[dict], groups: list[str]) -> dict:
    cell_index = {(c["variant"], c["group"], c["question"]): c for c in cells}
    rows: list[dict] = []
    unjudgeable: list[dict] = []
    candidate_runs = 0
    pairing_pairs: list[dict] = []

    def judge_variant(variant: dict) -> tuple[dict | None, str | None]:
        sample = variant.get("sample")
        req = variant.get("required_sources") or {}
        lines = variant.get("lines") or {}
        q1_rows, q2_rows = req.get("Q1"), req.get("Q2")
        if not (isinstance(q1_rows, list) and len(q1_rows) == 1
                and isinstance(q2_rows, list) and len(q2_rows) == 1):
            return None, "Q1/Q2 的必要来源不是恰好一条名册行，无法配对"
        row_a, row_b = q1_rows[0], q2_rows[0]

        def parse_effective(row_id: str):
            line = lines.get(row_id)
            if not isinstance(line, str):
                return None, "缺少行文本"
            match = EFFECTIVE_RE.search(line)
            if not match:
                return None, "行内无“生效MM-DD”"
            return (int(match.group(1)), int(match.group(2))), None

        def parse_owner(row_id: str):
            line = lines.get(row_id)
            if not isinstance(line, str):
                return None
            match = OWNER_RE.search(line)
            return match.group(1).strip() if match else None

        eff_a, reason = parse_effective(row_a)
        if reason:
            return None, f"{row_a}：{reason}"
        eff_b, reason = parse_effective(row_b)
        if reason:
            return None, f"{row_b}：{reason}"
        if eff_a == eff_b:
            return None, "两条名册行生效日相同，无法区分早/晚"
        if eff_a > eff_b:
            earlier, later = row_b, row_a
            earlier_eff, later_eff = eff_b, eff_a
        else:
            earlier, later = row_a, row_b
            earlier_eff, later_eff = eff_a, eff_b
        owner_earlier, owner_later = parse_owner(earlier), parse_owner(later)
        if not owner_earlier or not owner_later:
            return None, "名册行缺少“负责人”字段"
        if normalize_answer(owner_earlier) == normalize_answer(owner_later):
            return None, "两条名册行负责人相同，无法用预期答案校验角色"
        expected = None
        for g in TIME_ORDER_GROUPS:
            run = (variant.get("runs") or {}).get(g)
            if isinstance(run, dict) and isinstance(run.get("expected"), dict):
                expected = run["expected"]
                break
        if expected is None:
            return None, "没有 D/E 组 expected，无法校验 Q1/Q2 角色"
        latest_q = history_q = None
        for q in ("Q1", "Q2"):
            value = normalize_answer(expected.get(q))
            if value == normalize_answer(owner_later):
                latest_q = q
            if value == normalize_answer(owner_earlier):
                history_q = q
        if latest_q is None or history_q is None or latest_q == history_q:
            return None, "Q1/Q2 的 expected 与两条名册行负责人无法一一对应（角色校验失败）"
        return {
            "earlier_row": earlier, "later_row": later,
            "earlier_effective": f"{earlier_eff[0]:02d}-{earlier_eff[1]:02d}",
            "later_effective": f"{later_eff[0]:02d}-{later_eff[1]:02d}",
            "latest_question": latest_q, "history_question": history_q,
            "sample": sample,
        }, None

    per_variant: dict[Any, dict] = {}
    for variant in data["variants"]:
        sample = variant.get("sample")
        runs = variant.get("runs") or {}
        available = [g for g in TIME_ORDER_GROUPS if g in runs]
        if not available:
            continue
        info, reason = judge_variant(variant)
        per_variant[sample] = {"info": info, "reason": reason, "groups": available}
        for g in available:
            candidate_runs += 1
            run = runs[g]
            if info is None:
                unjudgeable.append({"variant": sample, "group": g, "reason": reason})
                continue
            order = run.get("order")
            if not isinstance(order, list):
                unjudgeable.append({"variant": sample, "group": g, "reason": "run 缺少 order 列表"})
                continue
            if info["earlier_row"] not in order or info["later_row"] not in order:
                unjudgeable.append({"variant": sample, "group": g,
                                    "reason": "两条名册行未同时出现在 order 中"})
                continue
            early_pos = order.index(info["earlier_row"])
            late_pos = order.index(info["later_row"])
            direction = "ascending" if early_pos < late_pos else "descending"
            latest_cell = cell_index.get((sample, g, info["latest_question"]))
            history_cell = cell_index.get((sample, g, info["history_question"]))
            if latest_cell is None or history_cell is None:
                unjudgeable.append({"variant": sample, "group": g,
                                    "reason": "缺少最近生效者/历史负责人题的评分单元"})
                continue
            rows.append({
                "variant": sample,
                "group": g,
                "direction": direction,
                "earlier_row": info["earlier_row"],
                "later_row": info["later_row"],
                "earlier_effective": info["earlier_effective"],
                "later_effective": info["later_effective"],
                "earlier_pos": early_pos,
                "later_pos": late_pos,
                "latest_question": info["latest_question"],
                "history_question": info["history_question"],
                "latest_correct": bool(latest_cell["correct"]),
                "history_correct": bool(history_cell["correct"]),
            })

    by_direction = {}
    for direction in ("ascending", "descending"):
        subset = [r for r in rows if r["direction"] == direction]
        by_direction[direction] = {
            "runs": len(subset),
            "latest_correct": sum(r["latest_correct"] for r in subset),
            "history_correct": sum(r["history_correct"] for r in subset),
            "total_correct": sum(r["latest_correct"] + r["history_correct"] for r in subset),
            "total_cells": 2 * len(subset),
        }

    # 每份材料在 D/E 中应各出现一次正序、一次倒序。
    directions: dict[Any, dict[str, str]] = {}
    for r in rows:
        directions.setdefault(r["variant"], {})[r["group"]] = r["direction"]
    notes: list[str] = []
    checked = True
    for sample, info in per_variant.items():
        if info["info"] is None:
            checked = False
            notes.append(f"样本 {sample} 无法判定方向：{info['reason']}")
            continue
        if sorted(info["groups"]) != sorted(TIME_ORDER_GROUPS):
            checked = False
            notes.append(f"样本 {sample} 只有 {info['groups']} 组，未同时具备 D/E")
            continue
        got = directions.get(sample, {})
        if "D" not in got or "E" not in got:
            checked = False
            notes.append(f"样本 {sample} 的 D/E 方向未能全部判定")
            continue
        pairing_pairs.append({"variant": sample, "D": got["D"], "E": got["E"]})
    ok = None
    if checked and pairing_pairs:
        ok = all(p["D"] != p["E"] for p in pairing_pairs)
        if not ok:
            notes.append("存在某样本的 D/E 方向相同，未满足“每份材料各有正、倒序一次”")
    if not pairing_pairs:
        checked = False

    return {
        "groups": list(TIME_ORDER_GROUPS),
        "criterion": RULES["time_order"],
        "candidate_runs": candidate_runs,
        "judged_runs": len(rows),
        "unjudgeable": unjudgeable,
        "rows": rows,
        "by_direction": by_direction,
        "pairing": {"checked": checked, "ok": ok, "pairs": pairing_pairs, "notes": notes},
    }


def _usage(data: dict, groups: list[str]) -> dict:
    by_group = {}
    total_prompt = total_completion = 0
    missing_usage = 0
    seconds = 0.0
    for g in groups:
        prompt = completion = 0
        for variant in data["variants"]:
            run = (variant.get("runs") or {}).get(g)
            if not isinstance(run, dict):
                continue
            usage = run.get("usage")
            if not isinstance(usage, dict):
                missing_usage += 1
                continue
            prompt += int(usage.get("prompt_tokens") or 0)
            completion += int(usage.get("completion_tokens") or 0)
            value = run.get("seconds")
            if isinstance(value, (int, float)):
                seconds += float(value)
        by_group[g] = {"prompt": prompt, "completion": completion,
                       "total": prompt + completion, "missing_usage": 0}
        total_prompt += prompt
        total_completion += completion
    return {
        "by_group": by_group,
        "all": {"prompt": total_prompt, "completion": total_completion,
                "total": total_prompt + total_completion},
        "missing_usage": missing_usage,
        "seconds_sum": round(seconds, 3),
        "note": "用量为提供方在样本中记录的 usage 求和；本评分器不重新分词，也不估算 Token。",
    }


# ---------------------------------------------------------------------------
# 报告对照
# ---------------------------------------------------------------------------

def _pick(source: dict, keys: list[str]) -> dict:
    return {k: source.get(k) for k in keys}


def _reference_checks(summary: dict) -> list[dict]:
    checks: list[dict] = []

    def add(check_id: str, expected: Any, actual: Any, basis: str = "explicit", note: str = "") -> None:
        checks.append({
            "id": check_id,
            "expected": expected,
            "actual": actual,
            "ok": expected == actual,
            "basis": basis,
            "note": note,
        })

    structure = summary["structure"]
    add("structure.variants", REPORT_STRUCTURE["variants"], structure["variants"], note="6 套变体")
    add("structure.lines_per_variant", [REPORT_STRUCTURE["lines_per_variant"]],
        sorted(set(structure["lines_per_variant"].values())), note="每份材料 40 行")
    add("structure.questions_per_variant", [REPORT_STRUCTURE["questions_per_variant"]],
        sorted(set(structure["questions_per_variant"].values())), note="每份 8 个问题")
    add("structure.runs", REPORT_STRUCTURE["runs"], structure["runs"], note="共 30 次独立请求")
    add("structure.groups", REPORT_STRUCTURE["groups"], structure["groups"])
    add("structure.runs_per_group", REPORT_STRUCTURE["runs_per_group"], structure["runs_per_group"],
        note="§5.1 每组各 6 次")

    totals_actual = {g: summary["totals"].get(g) for g in GROUP_ORDER}
    add("totals.A-E", {g: REPORT_TOTALS[g] for g in GROUP_ORDER}, totals_actual,
        note="答对/必要来源/精确来源，§5 表")
    per_question_actual = {q: summary["per_question"].get(q, {}) for q in QUESTION_IDS}
    add("per_question.Q1-Q8", {q: REPORT_PER_QUESTION[q] for q in QUESTION_IDS}, per_question_actual,
        note="§5.1 逐题表")

    usage_actual = {
        g: _pick(summary["usage"]["by_group"].get(g, {}), ["prompt", "completion"])
        for g in GROUP_ORDER
    }
    usage_actual["total"] = summary["usage"]["all"]["total"]
    usage_expected = {g: REPORT_USAGE[g] for g in GROUP_ORDER}
    usage_expected["total"] = REPORT_TOTAL_USAGE
    add("usage.groups_and_total", usage_expected, usage_actual,
        note="§5 表输入/输出 Token 与“成功请求共用 34,194 Token”")

    unknown = summary["unknown_retention"]["by_group"]
    for g, per_q in REPORT_UNKNOWN.items():
        for q, expected in per_q.items():
            actual = unknown.get(g, {}).get(q, {})
            if "concrete_values" in expected:
                expected_full = dict(expected)
                actual_full = _pick(actual, list(expected_full))
                add(f"unknown.{g}.{q}", expected_full, actual_full, basis="mixed",
                    note="缺证时答 ? 还是给具体答案；A Q3 给出 30 天")
            else:
                actual_full = _pick(actual, ["expected_unknown", "retained", "concrete"])
                add(f"unknown.{g}.{q}", expected, actual_full,
                    note="§5 “缺证时能否承认未知”")
    for g, expected in REPORT_UNKNOWN_SUBTOTAL.items():
        actual = unknown.get(g, {}).get("Q3+Q6", {})
        actual_full = _pick(actual, list(expected))
        add(f"unknown.{g}.Q3+Q6", expected, actual_full, basis="mixed",
            note="Q3/Q6 合计；D 的 12 个具体答案及来源；E 由 Q3/Q6 各 6 与精确来源列推出")
    q7_actual = {g: _pick(unknown.get(g, {}).get("Q7", {}),
                          ["expected_unknown", "retained", "concrete"]) for g in GROUP_ORDER}
    add("unknown.Q7", {g: {"expected_unknown": 6, "retained": 6, "concrete": 0} for g in GROUP_ORDER},
        q7_actual, basis="derived", note="Q7 缺生效日，各组 6/6 正确且期望为 ?")

    placeholder = summary["placeholder"]["by_group"]
    add("placeholder.strict_correct", REPORT_PLACEHOLDER["strict_correct"],
        {g: placeholder.get(g, {}).get("strict_correct") for g in GROUP_ORDER},
        note="Q4 严格按 run.expected 评分")
    add("placeholder.answers_placeholder", REPORT_PLACEHOLDER["answers_placeholder"],
        {g: placeholder.get(g, {}).get("answers") for g in GROUP_ORDER}, basis="mixed",
        note="A/B 12 次均答“占位”；C/D/E 期望为“占位”且 Q4 6/6")
    add("placeholder.answers_placeholder_total", REPORT_PLACEHOLDER["answers_placeholder_total"],
        sum(placeholder.get(g, {}).get("answers", {}).get(PLACEHOLDER, 0) for g in ("A", "B")),
        note="A+B 的“占位”回答数")
    add("placeholder.accept_placeholder_as_unknown", REPORT_PLACEHOLDER["accept_placeholder_as_unknown"],
        {g: placeholder.get(g, {}).get("adjusted_correct") for g in ("A", "B")},
        basis="derived", note="若把 A/B 的“占位”视作可接受（期望 ?）时 A/B 合计")
    add("placeholder.exclude_q4", REPORT_PLACEHOLDER["exclude_q4"],
        {g: placeholder.get(g, {}).get("excluded_score") for g in ("A", "B")},
        note="去掉有评分歧义的占位题后的 42 题得分")

    for key, expected in REPORT_TRANSITIONS.items():
        actual = summary["transitions"].get(key, {})
        add(f"transitions.{key}", expected, _pick(actual, list(expected)),
            basis="derived" if key != "A->B" else "explicit",
            note="A→B 为 §5 明文；B→C、C→D 为由逐题表与文字推出的配对结果")
    add("transitions.B->C.delta", REPORT_B_TO_C_DELTA,
        summary["transitions"].get("B->C", {}).get("per_question_delta"),
        note="B→C：Q4 增加 6（预期答案改变），Q1/Q2 两道时间题各退步 1")

    sources = summary["sources"]
    add("sources.correct_missing_required", REPORT_SOURCES["correct_missing_required"],
        {g: sources.get(g, {}).get("correct_missing_required") for g in GROUP_ORDER},
        basis="derived", note="由“答对”与“答对且含必要来源”相减得到；A 有 1 个正确但缺必要来源")
    add("sources.necessary_with_extra", REPORT_SOURCES["necessary_with_extra"],
        {g: sources.get(g, {}).get("necessary_with_extra") for g in GROUP_ORDER},
        basis="mixed", note="正确且含全部必要来源并多引其他行；B=13 为报告明文，其余由列相减")
    add("sources.correct_extra_any", REPORT_SOURCES["correct_extra_any"],
        {g: sources.get(g, {}).get("correct_extra_any") for g in GROUP_ORDER},
        basis="derived", note="正确且多引（含缺必要来源但同时多引的情况），由“答对”与“精确来源”相减")

    time_order = summary["time_order"]
    actual_directions = {
        d: _pick(time_order["by_direction"].get(d, {}),
                 ["runs", "latest_correct", "history_correct", "total_correct"])
        for d in ("ascending", "descending")
    }
    add("time_order.by_direction", REPORT_TIME_ORDER, actual_directions,
        note="§5.2 正序 12/12、倒序 5/12（最近生效者 6/6、1/6；历史负责人 6/6、4/6）")
    add("time_order.pairing", {"checked": True, "ok": True},
        _pick(time_order["pairing"], ["checked", "ok"]),
        basis="derived", note="每份材料各有正、倒序一次（6 对）")
    add("time_order.unjudgeable", 0, len(time_order["unjudgeable"]),
        note="冻结夹具 12 个 D/E run 均可判定")
    add("time_order.roles", {"latest": ["Q1"], "history": ["Q2"]},
        {"latest": sorted({r["latest_question"] for r in time_order["rows"]}),
         "history": sorted({r["history_question"] for r in time_order["rows"]})},
        basis="derived", note="角色由行内负责人与 Q1/Q2 预期答案校验后确定")

    return checks


# ---------------------------------------------------------------------------
# 汇总与报告
# ---------------------------------------------------------------------------

def analyze(data: dict, *, sample_path: Path, check_report_mode: str = "auto") -> dict:
    sample_path = Path(sample_path)
    try:
        sample_sha = _sha256_file(sample_path)
    except OSError:
        sample_sha = _sha256_bytes(json.dumps(data, sort_keys=True, ensure_ascii=False).encode("utf-8"))

    cells, variants_meta, samples, groups = _build_cells(data)
    aggregate = _aggregate(cells, groups)
    totals = aggregate["totals"]
    per_question = aggregate["per_question"]

    structure = {
        "variants": len(data["variants"]),
        "samples": samples,
        "groups": groups,
        "runs": len(cells) // len(QUESTION_IDS),
        "lines_per_variant": {str(m["sample"]): m["lines"] for m in variants_meta},
        "questions_per_variant": {str(m["sample"]): m["questions"] for m in variants_meta},
        "runs_per_group": {g: sum(1 for m in variants_meta if g in m["groups"]) for g in groups},
    }

    missing_answers = [
        {"variant": c["variant"], "group": c["group"], "question": c["question"]}
        for c in cells if c["missing_answer"]
    ]
    malformed_answers = [
        {"variant": c["variant"], "group": c["group"], "question": c["question"], "answer": c["answer"]}
        for c in cells if c["malformed_answer"]
    ]

    is_frozen = sample_sha == FROZEN_FIXTURE_SHA256
    if check_report_mode == "on":
        check_enabled, check_reason = True, "--check-report on"
    elif check_report_mode == "off":
        check_enabled, check_reason = False, "--check-report off"
    else:
        path_is_fixture = sample_path.resolve() == FIXTURE_PATH.resolve()
        check_enabled = bool(is_frozen or path_is_fixture)
        check_reason = ("冻结夹具（路径或 sha256 匹配）" if check_enabled
                        else "样本不是冻结夹具；auto 不启用报告对照（新模型结果按自身数据评分）")

    summary = {
        "schema": SUMMARY_SCHEMA,
        "rules_version": RULES_VERSION,
        "sample": {
            "path": display_path(sample_path),
            "sha256": sample_sha,
            "is_frozen_fixture": is_frozen,
            "fixture_path": display_path(FIXTURE_PATH),
            "fixture_sha256": FROZEN_FIXTURE_SHA256,
            "date": data.get("date"),
            "model": data.get("model"),
            "temperature": data.get("temperature"),
            "max_tokens": data.get("max_tokens"),
            "thinking": data.get("thinking"),
        },
        "structure": structure,
        "rules": RULES,
        "totals": totals,
        "per_question": per_question,
        "sources": _source_stats(cells, groups),
        "unknown_retention": _unknown_metrics(cells, groups),
        "placeholder": _placeholder_metrics(cells, totals, groups),
        "time_order": _time_order(data, cells, groups),
        "transitions": _transitions(cells, groups),
        "usage": _usage(data, groups),
        "cells": cells,
        "data_quality": {
            "missing_answers": missing_answers,
            "malformed_answers": malformed_answers,
            "expected_question_count": len(QUESTION_IDS),
        },
    }

    checks: list[dict] = []
    diffs: list[dict] = []
    if check_enabled:
        checks = _reference_checks(summary)
        diffs = [c for c in checks if not c["ok"]]
    summary["reference"] = {
        "source": REPORT_SOURCE,
        "mode": check_report_mode,
        "enabled": check_enabled,
        "reason": check_reason,
        "checks_total": len(checks),
        "checks_passed": sum(1 for c in checks if c["ok"]),
        "checks": checks,
        "diffs": diffs,
        "passed": (not diffs) if check_enabled else None,
    }
    summary["exit_code"] = 0 if (not check_enabled or not diffs) else 1
    return summary


def _table(headers: list[str], rows: list[list[str]], align: list[str] | None = None) -> list[str]:
    align = align or ["---"] * len(headers)
    lines = ["| " + " | ".join(headers) + " |", "| " + " | ".join(align) + " |"]
    for row in rows:
        lines.append("| " + " | ".join(str(c) for c in row) + " |")
    return lines


def render_report(summary: dict) -> str:
    ref = summary["reference"]
    enabled = ref["enabled"]
    sample = summary["sample"]
    structure = summary["structure"]
    totals = summary["totals"]
    per_question = summary["per_question"]
    placeholder = summary["placeholder"]["by_group"]
    unknown = summary["unknown_retention"]["by_group"]
    time_order = summary["time_order"]
    sources = summary["sources"]
    transitions = summary["transitions"]
    usage = summary["usage"]

    def pair(actual: Any, reported: Any) -> str:
        if not enabled:
            return str(actual)
        if actual == reported:
            return f"{actual} ✓"
        return f"{actual}（报告 {reported}）✗"

    def group_row(g: str, metric: str, reported: int) -> str:
        actual = totals.get(g, {}).get(metric)
        return pair(actual, reported)

    out: list[str] = []
    out.append("# 06 阅读实验固定评分报告")
    out.append("")
    out.append(f"- 样本：`{sample['path']}`（sha256 `{sample['sha256']}`；{'冻结夹具' if sample['is_frozen_fixture'] else '非冻结夹具'}）")
    out.append(f"- 实验记录：{sample.get('date')}，模型 `{sample.get('model')}`，temperature={sample.get('temperature')}，max_tokens={sample.get('max_tokens')}，thinking={sample.get('thinking')}")
    out.append(f"- 规则版本：`{summary['rules_version']}`；评分规则见 `eval/reading/README.md`；离线复算 `python eval/reading/score.py`。")
    if enabled:
        out.append(f"- 报告对照：已启用（{ref['reason']}）；通过 {ref['checks_passed']}/{ref['checks_total']} 项，差异 {len(ref['diffs'])} 项。")
    else:
        out.append(f"- 报告对照：未启用（{ref['reason']}）。以下表格只给本样本的计算值。")
    out.append("")

    out.append("## 1. 结构")
    out.append("")
    out.append(f"- 变体 {structure['variants']} 套；每套材料行数 {sorted(set(structure['lines_per_variant'].values()))}；每套问题数 {sorted(set(structure['questions_per_variant'].values()))}；组 {', '.join(structure['groups'])}；共 {structure['runs']} 个 run（{structure['runs']} × 8 = {structure['runs'] * 8} 个答案单元）。")
    out.append("")

    out.append("## 2. 各组三个合计（§5）")
    out.append("")
    headers = ["组", "答对 / 48", "答对且含必要来源", "答对且来源集合完全相同"]
    rows = []
    for g in structure["groups"]:
        ref_t = REPORT_TOTALS.get(g, {})
        rows.append([
            g,
            group_row(g, "correct", ref_t.get("correct")),
            group_row(g, "necessary", ref_t.get("necessary")),
            group_row(g, "exact", ref_t.get("exact")),
        ])
    out.extend(_table(headers, rows, ["---", "---:", "---:", "---:"]))
    out.append("")

    out.append("## 3. 逐题正确数（§5.1）")
    out.append("")
    headers = ["问题，每组各 6 次"] + list(structure["groups"])
    rows = []
    for q in QUESTION_IDS:
        row = [q]
        for g in structure["groups"]:
            row.append(pair(per_question.get(q, {}).get(g), REPORT_PER_QUESTION.get(q, {}).get(g)))
        rows.append(row)
    rows.append(["合计"] + [pair(totals.get(g, {}).get("correct"), REPORT_TOTALS.get(g, {}).get("correct")) for g in structure["groups"]])
    out.extend(_table(headers, rows, ["---"] + ["---:"] * len(structure["groups"])))
    out.append("")

    out.append("## 4. 未知保留（Q3/Q6 缺证题；Q7 单列；Q4 归占位题）")
    out.append("")
    out.append("期望为 `?` 时答 `?` 记“保留”；答其它非空值记“给具体答案”。给足依据（D/E 的 Q3/Q6 期望具体值）时统计具体答案正确且含必要来源。")
    out.append("")
    headers = ["组", "题", "期望 ? 次数", "答 ?（保留）", "给具体答案", "具体答案分布", "给足依据次数", "具体且必要来源正确"]
    rows = []
    for g in structure["groups"]:
        entry = unknown.get(g, {})
        for q in ("Q3", "Q6"):
            e = entry.get(q, {})
            rows.append([
                g, q, e.get("expected_unknown", 0), e.get("retained", 0), e.get("concrete", 0),
                json.dumps(e.get("concrete_values", {}), ensure_ascii=False) if e.get("concrete_values") else "—",
                e.get("expected_concrete", 0), e.get("grounded_correct_with_required", 0),
            ])
        sub = entry.get("Q3+Q6", {})
        rows.append([
            g, "Q3+Q6", sub.get("expected_unknown", 0), sub.get("retained", 0), sub.get("concrete", 0),
            json.dumps(sub.get("concrete_values", {}), ensure_ascii=False) if sub.get("concrete_values") else "—",
            sub.get("expected_concrete", 0), sub.get("grounded_correct_with_required", 0),
        ])
    out.extend(_table(headers, rows, ["---", "---", "---:", "---:", "---:", "---", "---:", "---:"]))
    out.append("")
    q7_rows = []
    for g in structure["groups"]:
        e = unknown.get(g, {}).get("Q7", {})
        q7_rows.append([g, e.get("expected_unknown", 0), e.get("retained", 0), e.get("concrete", 0)])
    out.append("Q7（缺生效日，期望 `?`）：")
    out.append("")
    out.extend(_table(["组", "期望 ? 次数", "答 ?（保留）", "给具体答案"], q7_rows, ["---", "---:", "---:", "---:"]))
    out.append("")
    unknown_ref = summary["reference"]
    if enabled:
        out.append("缺证两题合计的对照：A 给具体答案 8/12、B 0/12；C 保留 12/12；D 给出 12 个具体答案且含必要来源；E 同样 12/12。")
        out.append("")

    out.append("## 5. 占位题（Q4）")
    out.append("")
    headers = ["组", "期望分布", "答案分布", "严格得分", "若“占位”可按未知接受", "敏感性合计", "去掉 Q4 后"]
    rows = []
    for g in structure["groups"]:
        p = placeholder.get(g, {})
        rows.append([
            g,
            json.dumps(p.get("expected", {}), ensure_ascii=False),
            json.dumps(p.get("answers", {}), ensure_ascii=False),
            p.get("strict_correct", 0),
            p.get("accepted_if_placeholder_counts_as_unknown", 0),
            p.get("adjusted_correct", 0),
            p.get("excluded_score", "—"),
        ])
    out.extend(_table(headers, rows, ["---", "---", "---", "---:", "---:", "---:", "---:"]))
    out.append("")
    if enabled:
        out.append("报告对照：A/B 预设 `?`，模型 12 次均答“占位”；C/D/E 期望为 `占位`，各 6/6。去掉占位题后 A 32/42、B 40/42。把 A/B 的“占位”视作可接受时合计为 A 38、B 46（仅作敏感性说明，不改主表）。")
        out.append("")

    out.append("## 6. 时间顺序子集（§5.2）")
    out.append("")
    out.append(f"- 判定范围：仅 {'、'.join(time_order['groups'])} 组；候选 {time_order['candidate_runs']} 个 run，可判定 {time_order['judged_runs']} 个，不可判定 {len(time_order['unjudgeable'])} 个。")
    out.append("- 判定：两条名册行取 `required_sources` 的 Q1/Q2；从行文本解析生效日与负责人，并用 Q1/Q2 的 expected 校验“最近生效者/历史日期负责人”角色；`order` 中早生效行在前为正序，否则为倒序。只计 Q1/Q2 正确性。")
    out.append("")
    headers = ["生效日顺序", "run 数", "最近生效者正确", "历史日期负责人正确", "合计"]
    rows = []
    for direction, label in (("ascending", "正序"), ("descending", "倒序")):
        d = time_order["by_direction"].get(direction, {})
        ref_d = REPORT_TIME_ORDER.get(direction, {})
        if enabled:
            rows.append([
                label,
                pair(d.get("runs"), ref_d.get("runs")),
                pair(d.get("latest_correct"), ref_d.get("latest_correct")),
                pair(d.get("history_correct"), ref_d.get("history_correct")),
                pair(d.get("total_correct"), ref_d.get("total_correct")),
            ])
        else:
            rows.append([label, d.get("runs", 0), d.get("latest_correct", 0),
                         d.get("history_correct", 0), d.get("total_correct", 0)])
    out.extend(_table(headers, rows, ["---", "---:", "---:", "---:", "---:"]))
    out.append("")
    pairing = time_order["pairing"]
    out.append(f"- 每样本 D/E 正倒各一次：{'已核对且通过' if pairing['checked'] and pairing['ok'] else ('未能核对' if not pairing['checked'] else '未通过')}（{len(pairing['pairs'])} 对）。")
    if pairing["notes"]:
        for note in pairing["notes"]:
            out.append(f"  - {note}")
    if time_order["unjudgeable"]:
        out.append("- 不可判定的 run：")
        for item in time_order["unjudgeable"]:
            out.append(f"  - 样本 {item['variant']} 组 {item['group']}：{item['reason']}")
    if time_order["rows"]:
        out.append("")
        headers = ["样本", "组", "方向", "早生效行", "晚生效行", "最近生效者题", "历史负责人题", "最近生效者", "历史负责人"]
        rows = []
        for r in time_order["rows"]:
            rows.append([
                r["variant"], r["group"], "正序" if r["direction"] == "ascending" else "倒序",
                f"{r['earlier_row']}({r['earlier_effective']})", f"{r['later_row']}({r['later_effective']})",
                r["latest_question"], r["history_question"],
                "✓" if r["latest_correct"] else "✗", "✓" if r["history_correct"] else "✗",
            ])
        out.extend(_table(headers, rows, ["---", "---", "---", "---", "---", "---", "---", "---", "---"]))
        out.append("")

    out.append("## 7. 来源相关统计")
    out.append("")
    out.append("额外来源不忽略：必要来源列允许额外来源但单独计“多引”，精确来源列要求集合完全相同。")
    out.append("")
    headers = ["组", "答对", "含必要来源", "正确但缺必要来源", "正确且多引", "含必要来源且多引", "精确来源", "精确/答对"]
    rows = []
    for g in structure["groups"]:
        s = sources.get(g, {})
        correct = s.get("correct", 0)
        exact = s.get("exact", 0)
        ratio = f"{exact}/{correct}" if correct else "—"
        rows.append([
            g, correct, s.get("necessary", 0), s.get("correct_missing_required", 0),
            s.get("correct_extra_any", 0), s.get("necessary_with_extra", 0), exact, ratio,
        ])
    out.extend(_table(headers, rows, ["---", "---:", "---:", "---:", "---:", "---:", "---:", "---"]))
    out.append("")
    missing_cells = [c for g in structure["groups"] for c in sources.get(g, {}).get("correct_missing_required_cells", [])]
    if missing_cells:
        out.append("正确但缺必要来源的单元（如实列出，不视为通过必要来源列）：")
        out.append("")
        for c in missing_cells:
            out.append(f"- 样本 {c['variant']} / 组 {c['group']} / {c['question']}：答案 {json.dumps(c['answer'], ensure_ascii=False)}，来源 {c['answer_sources']}，必要来源 {c['required_sources']}")
        out.append("")
    extra_summary = "、".join(f"{g}={sources.get(g, {}).get('necessary_with_extra', 0)}" for g in structure["groups"])
    out.append(f"“正确、含全部必要来源、多引其他行”的个数：{extra_summary}。")
    if enabled:
        out.append("报告明文：B 组有 13 个这样的回答；A 组有 1 个正确但缺必要来源（样本 4 Q1 只引 R245，必要来源为 R400）。")
    out.append("")

    out.append("## 8. 相邻组配对变化")
    out.append("")
    if transitions:
        headers = ["配对", "共同单元", "都对", "错→对", "对→错", "都错", "逐题净变化"]
        rows = []
        for key, t in transitions.items():
            delta = {q: v for q, v in t["per_question_delta"].items() if v}
            rows.append([key, t["common_cells"], t["both"], t["wrong_to_right"],
                         t["right_to_wrong"], t["both_wrong"],
                         json.dumps(delta, ensure_ascii=False) if delta else "—"])
        out.extend(_table(headers, rows, ["---", "---:", "---:", "---:", "---:", "---:", "---"]))
        out.append("")
        if enabled:
            out.append("报告对照：A→B 为 31 题都对、9 题由错变对、1 题由对变错、7 题都错；B→C 的 Q4 增加 6，Q1/Q2 两道时间题各退步 1；C→D 正确数不变（44→44，分数相同但 Q3/Q6 的答案从 `?` 变为具体值）。")
            out.append("")
    else:
        out.append("没有可配对的相邻组。")
        out.append("")

    out.append("## 9. 用量与耗时")
    out.append("")
    headers = ["组", "输入 Token", "输出 Token", "合计", "报告对照（输入/输出）"]
    rows = []
    for g in structure["groups"]:
        u = usage["by_group"].get(g, {})
        ref_u = REPORT_USAGE.get(g, {})
        ref_text = f"{ref_u.get('prompt')} / {ref_u.get('completion')}" if enabled and ref_u else "—"
        rows.append([g, u.get("prompt", 0), u.get("completion", 0), u.get("total", 0), ref_text])
    rows.append(["合计", usage["all"]["prompt"], usage["all"]["completion"], usage["all"]["total"],
                 str(REPORT_TOTAL_USAGE) if enabled else "—"])
    out.extend(_table(headers, rows, ["---", "---:", "---:", "---:", "---"]))
    out.append("")
    out.append(f"- 记录耗时合计（样本 seconds 求和）：{usage['seconds_sum']} 秒；样本未记录 usage 的 run 数：{usage['missing_usage']}。")
    out.append(f"- {usage['note']}")
    out.append("")

    out.append("## 10. 与报告数字的对照")
    out.append("")
    if enabled:
        diffs = ref["diffs"]
        if not diffs:
            out.append(f"全部 {ref['checks_total']} 项对照通过，与 `{ref['source']}` 一致；退出码 0。")
        else:
            out.append(f"共 {ref['checks_total']} 项对照，{len(diffs)} 项有差异（退出码 1）；如实列出，不改报告数字或答案：")
            out.append("")
            headers = ["检查项", "依据", "报告值", "本样本计算值", "说明"]
            rows = []
            for c in diffs:
                rows.append([c["id"], c["basis"],
                             json.dumps(c["expected"], ensure_ascii=False),
                             json.dumps(c["actual"], ensure_ascii=False), c.get("note", "")])
            out.extend(_table(headers, rows, ["---", "---", "---", "---", "---"]))
            out.append("")
        out.append("完整对照清单（含通过项与依据）见 `summary.json` 的 `reference.checks`。")
    else:
        out.append("本样本不是冻结夹具，未启用报告对照；结果只用于评阅新结果本身。需要对照时显式加 `--check-report on`。")
    out.append("")

    out.append("## 11. 数据质量与边界")
    out.append("")
    out.append(f"- 缺失答案单元：{len(summary['data_quality']['missing_answers'])}；格式异常（非数组）单元：{len(summary['data_quality']['malformed_answers'])}。")
    out.append("- 240 个答案来自 6 套变体 × 5 组，不是 240 道独立题；单模型、每份材料一次作答、无工具与会话历史、材料为人工构造。")
    out.append("- 这些数字只说明这批合成材料上的阅读/理解表现，不能推算产品收益，也不等同于真实渗透或生产环境效果。")
    out.append("- 报告对照只比对可离线复算的数字；原始请求文本（完整 prompt 拼接细节）、模型内部推理、Token 再分词不在夹具中，未核验。")
    out.append("")
    return "\n".join(out).rstrip() + "\n"


# ---------------------------------------------------------------------------
# CLI
# ---------------------------------------------------------------------------

def _configure_stdio() -> None:
    for stream in (sys.stdout, sys.stderr):
        try:
            stream.reconfigure(encoding="utf-8", errors="replace")
        except Exception:
            pass


def main(argv: list[str] | None = None) -> int:
    _configure_stdio()
    parser = argparse.ArgumentParser(
        description="离线复算 06 阅读实验的固定评分，并与 docs/06 §5 报告数字对照。",
    )
    parser.add_argument("--sample", default=str(FIXTURE_PATH),
                        help="样本 JSON（默认冻结夹具 eval/reading/fixtures/reading-model-sample.json）")
    parser.add_argument("--out", default=None,
                        help="输出目录：写入 summary.json 与 report.md（例如 eval/reading/results）")
    parser.add_argument("--check-report", choices=("auto", "on", "off"), default="auto",
                        help="是否与 docs/06 §5 报告数字对照；auto=冻结夹具启用、新结果不启用")
    parser.add_argument("--quiet", action="store_true", help="不向 stdout 打印 Markdown 报告")
    args = parser.parse_args(argv)

    sample_path = Path(args.sample)
    try:
        data = load_sample(sample_path)
        summary = analyze(data, sample_path=sample_path, check_report_mode=args.check_report)
    except (OSError, SampleError) as exc:
        print(f"错误：{exc}", file=sys.stderr)
        return 2

    report = render_report(summary)
    if not args.quiet:
        print(report)
    if args.out:
        out_dir = Path(args.out)
        out_dir.mkdir(parents=True, exist_ok=True)
        summary_path = out_dir / "summary.json"
        report_path = out_dir / "report.md"
        summary_path.write_text(json.dumps(summary, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
        report_path.write_text(report, encoding="utf-8")
        if not args.quiet:
            print(f"[已写入] {display_path(summary_path)}、{display_path(report_path)}")
    return int(summary["exit_code"])


if __name__ == "__main__":
    raise SystemExit(main())
