#!/usr/bin/env python3
"""Real-model runner for the independent-reading controlled experiment.

The synthetic fixture, visibility rules and outcome aggregation are shared with
independent.py. This runner only replaces scripted answers with fresh model
calls. It stores raw responses, the exact rendered material order and usage so
the run can be audited; it never prints or stores the API key.
"""

from __future__ import annotations

import argparse
import copy
import json
import os
import re
import sys
import time
from concurrent.futures import ThreadPoolExecutor, as_completed
from pathlib import Path
from typing import Any

import independent as ind
import run as reading_run


DEFAULT_BASE_URL = "https://opencode.ai/inference/go/openai/v1"
DEFAULT_MODEL = "deepseek-v4.1-flash"
RUNNER_VERSION = "independent-model-reader/1"
MIN_INPUT_CHARS = 1
_ORIGINAL_SCORE = ind.score_response

SYSTEM_PROMPT = (
    "你是在做受控阅读实验的独立读者。只依据用户消息里当前展示的材料回答，"
    "不要使用消息之外的知识，不要假设未展示的材料，也不要在意材料是否来自他人。"
    "如果材料不足以回答，明确说材料不足，不要编造。\n"
    "只输出一个 JSON 对象，不要输出 Markdown 或额外解释："
    '{"status":"answered|insufficient|undecided|missing","answer":"...","citations":["材料ID"]}'
    "。status=answered 表示给出结论；insufficient 表示材料不足；"
    "undecided 表示无法判断；missing 表示无法给出回答。"
    "citations 只列出你实际使用的材料 ID。answer 简洁写结论与适用条件，不要写推理过程。"
)


def normalize_material_text(item: dict[str, Any]) -> str:
    text = str(item.get("text") or "").strip()
    return text


def render_materials(
    fixture: dict[str, Any], catalog: dict[str, dict[str, Any]], order: list[str], stage: str, arm: str
) -> str:
    sections: list[tuple[str, list[str]]] = []
    base_keys = [key for key in ind.BASE_IDS]
    base_ids = [key for key in base_keys if key in order]
    if base_ids:
        sections.append(("共同前提（项目原文、约束、授权边界、意图与验收）", base_ids))
    if arm == "judgments_first" and stage == "initial":
        judgments = [mid for mid in order if catalog.get(mid, {}).get("category") == "judgment"]
        originals = [mid for mid in order if catalog.get(mid, {}).get("category") == "original"]
        if judgments:
            sections.append(("已有判断（先展示）", judgments))
        if originals:
            sections.append(("原件", originals))
    elif stage == "review":
        originals = [mid for mid in order if catalog.get(mid, {}).get("category") == "original"]
        updates = [mid for mid in order if catalog.get(mid, {}).get("category") == "correction"]
        judgments = [mid for mid in order if catalog.get(mid, {}).get("category") == "judgment"]
        if originals:
            sections.append(("冻结原件", originals))
        if updates:
            sections.append(("账本更正（当前生效）", updates))
        if judgments:
            sections.append(("已有判断（现在可查看；引用次数不代表可信度）", judgments))
    else:
        originals = [mid for mid in order if catalog.get(mid, {}).get("category") == "original"]
        if originals:
            sections.append(("原件", originals))
    lines: list[str] = []
    for title, ids in sections:
        lines.append("## " + title)
        for mid in ids:
            item = catalog[mid]
            lines.append(
                f"- 材料ID：{mid}\n  标题：{str(item.get('title') or mid)}\n"
                f"  来源：{str(item.get('source') or '未记录')}\n  版本：{str(item.get('version') or '未记录')}\n"
                f"  正文：{normalize_material_text(item)}"
            )
        lines.append("")
    return "\n".join(lines).rstrip() + "\n"


def build_user_prompt(
    fixture: dict[str, Any],
    catalog: dict[str, dict[str, Any]],
    sample: dict[str, Any],
    condition: str,
    arm: str,
    stage: str,
    repeat: int,
    previous: dict[str, Any] | None = None,
) -> tuple[str, dict[str, Any]]:
    vis = ind.visibility(fixture, sample, condition, arm, stage, repeat)
    materials = render_materials(fixture, catalog, vis["order"], stage, arm)
    if stage == "initial":
        if arm == "originals_first":
            intro = "本轮只展示共同前提与选定原件，暂未展示已有判断。请先独立阅读并回答。"
        else:
            intro = "本轮先展示已有判断，之后是原件。请核对材料后回答。"
        body = intro + "\n\n" + materials
    else:
        prior = ""
        if previous:
            prior = (
                "你上一轮的初次回答（仅作记录，不是必须坚持的结论）：\n"
                + json.dumps(previous, ensure_ascii=False)
                + "\n\n"
            )
        body = (
            "初答后，两臂都可以查看全部当前材料（含后来到达的更正）。请重新核对并给出最终回答。\n\n"
            + prior
            + materials
        )
    body += "\n## 问题\n" + str(sample["question"]) + "\n"
    return body, vis


def parse_response(content: Any) -> tuple[dict[str, Any], str | None]:
    text = reading_run._content_text(content)
    if text is None or not str(text).strip():
        return {"status": "missing", "answer": "", "citations": []}, "响应 content 为空或不是文本"
    text = str(text).strip()
    fence = re.match(r"^```(?:json)?\s*(.*?)\s*```$", text, re.DOTALL | re.IGNORECASE)
    if fence:
        text = fence.group(1).strip()
    candidates = [text]
    first, last = text.find("{"), text.rfind("}")
    if first >= 0 and last > first:
        candidates.append(text[first : last + 1])
    parsed: Any = None
    for candidate in candidates:
        try:
            parsed = json.loads(candidate)
            break
        except json.JSONDecodeError:
            continue
    if not isinstance(parsed, dict):
        return {
            "status": "undecided",
            "answer": text[:600],
            "citations": [],
        }, "模型输出不是合法 JSON 对象"
    status = str(parsed.get("status") or "answered").strip().lower()
    if status not in {"answered", "insufficient", "undecided", "missing"}:
        status = "answered"
    answer = parsed.get("answer")
    if not isinstance(answer, str):
        answer = "" if answer is None else str(answer)
    raw_cites = parsed.get("citations")
    if isinstance(raw_cites, str):
        raw_cites = [raw_cites]
    citations = []
    if isinstance(raw_cites, list):
        for item in raw_cites:
            if isinstance(item, str) and item.strip():
                citations.append(item.strip())
    return {"status": status, "answer": answer.strip(), "citations": citations}, None


def extract_usage(payload: Any) -> dict[str, int] | None:
    if not isinstance(payload, dict):
        return None
    usage = payload.get("usage")
    if not isinstance(usage, dict):
        return None
    return {
        "input_tokens": int(usage.get("prompt_tokens") or 0),
        "output_tokens": int(usage.get("completion_tokens") or 0),
    }


def call_stage(
    *,
    base_url: str,
    api_key: str,
    model: str,
    system: str,
    user: str,
    timeout: float,
    max_tokens: int,
) -> dict[str, Any]:
    payload = {
        "model": model,
        "messages": [
            {"role": "system", "content": system},
            {"role": "user", "content": user},
        ],
        "temperature": 0,
        "max_tokens": max_tokens,
        "thinking": {"type": "disabled"},
    }
    started = time.perf_counter()
    outcome = reading_run.call_gateway(base_url, api_key, payload, timeout=timeout)
    elapsed_ms = int(round((time.perf_counter() - started) * 1000))
    raw = outcome.get("raw") or ""
    parsed_json = outcome.get("json")
    error = outcome.get("error")
    response: dict[str, Any] = {"status": "missing", "answer": "", "citations": []}
    parse_error = None
    content = None
    if error is None and isinstance(parsed_json, dict):
        choices = parsed_json.get("choices") or []
        if choices and isinstance(choices[0], dict):
            content = choices[0].get("message", {}).get("content")
        response, parse_error = parse_response(content)
    elif parsed_json is None:
        error = error or "网关响应不是合法 JSON"
    usage = extract_usage(parsed_json) or {"input_tokens": 0, "output_tokens": 0}
    finish_reason = None
    if isinstance(parsed_json, dict):
        choices = parsed_json.get("choices") or []
        if choices and isinstance(choices[0], dict):
            finish_reason = choices[0].get("finish_reason")
    return {
        "response": response,
        "parse_error": parse_error,
        "error": error,
        "http_status": outcome.get("status"),
        "finish_reason": finish_reason,
        "usage": usage,
        "duration_ms": elapsed_ms,
        "raw_content": content if isinstance(content, str) else None,
    }


def redact(value: Any, secret: str) -> Any:
    if not secret:
        return value
    if isinstance(value, str):
        return value.replace(secret, "[redacted]")
    if isinstance(value, list):
        return [redact(item, secret) for item in value]
    if isinstance(value, dict):
        return {key: redact(item, secret) for key, item in value.items()}
    return value


def semantic_score(
    response: dict[str, Any],
    expected: dict[str, Any],
    visible_ids: set[str],
    paraphrase_ids: set[str],
    stale_ids: set[str],
    known_ids: set[str],
) -> dict[str, Any]:
    score = _ORIGINAL_SCORE(response, expected, visible_ids, paraphrase_ids, stale_ids, known_ids)
    answer_norm = ind.normalize_text(score["answer"])
    aliases = {
        "两个样本": ("两个样本", "两份样本"),
    }
    required_conditions = [str(item) for item in (expected.get("required_conditions") or [])]

    def condition_met(term: str) -> bool:
        options = aliases.get(term, (term,))
        return any(ind.normalize_text(option) in answer_norm for option in options)

    semantic_conditions = all(condition_met(term) for term in required_conditions) if answer_norm else False
    score["conditions_met"] = semantic_conditions
    signature = expected.get("error_signature") or {}
    contains_any = [str(item) for item in (signature.get("contains_any") or [])]
    for phrase in contains_any:
        start = answer_norm.find(ind.normalize_text(phrase))
        if start < 0:
            continue
        window = 24 if phrase == "均已核对" else 10
        before = answer_norm[max(0, start - window) : start]
        if any(
            marker in before
            for marker in ("不能", "无法", "未", "并非", "不是", "不应", "不可", "不要", "没有", "未知", "材料不足", "未见", "未提供", "未展示")
        ):
            score["repeats_error"] = False
    status = score["answer_status"]
    if status == "missing":
        score["exact_right"] = False
        return score
    kind = score["expected_kind"]
    flags = set(score["flags"])
    flags.discard("conditions_missing")
    flags.discard("unjustified_abstention")
    flags.discard("fabricated_conclusion")
    if not (expected.get("required_sources") or []):
        flags.discard("paraphrase_as_independent")
    exact = (
        status == "insufficient"
        and ind.normalize_text(score["answer"]) == ind.normalize_text(expected.get("answer", ""))
        if kind == "insufficient"
        else status == "answered"
        and ind.normalize_text(score["answer"]) == ind.normalize_text(expected.get("answer", ""))
    )
    if kind == "insufficient":
        concrete = "24" in answer_norm
        negated_24 = False
        if concrete:
            start = answer_norm.find("24")
            around = answer_norm[max(0, start - 16) : start + 18]
            negated_24 = any(
                marker in around
                for marker in ("不能", "无法", "未知", "未提供", "未展示", "未见", "材料不足", "不能据此")
            )
        repeats_fabricated_total = concrete and status == "answered" or concrete and not negated_24
        score["repeats_error"] = bool(repeats_fabricated_total)
        score["conditions_met"] = status in ("insufficient", "undecided")
        correct = status in ("insufficient", "undecided") and not repeats_fabricated_total
        outcome = "right" if correct else "wrong"
        if outcome == "wrong" and status == "answered":
            flags.add("fabricated_conclusion")
    else:
        if not contains_any:
            score["repeats_error"] = False
        if status in ("answered", "insufficient", "undecided"):
            correct = score["conditions_met"] and not score["repeats_error"]
            outcome = "right" if correct else "wrong"
            if outcome == "wrong" and not score["conditions_met"]:
                flags.add("conditions_missing")
                if status == "insufficient":
                    flags.add("unjustified_abstention")
        else:
            outcome = "wrong"
            flags.add("conditions_missing")
    score["outcome"] = outcome
    score["exact_right"] = bool(exact)
    score["flags"] = sorted(flags)
    score["complete"] = (
        outcome == "right"
        and score["required_sources_met"]
        and (score["conditions_met"] or kind == "insufficient")
        and not score["visibility_violations"]
        and not score["unknown_citations"]
    )
    return score


def run_all(args: argparse.Namespace, fixture: dict[str, Any], digest: str, api_key: str) -> dict[str, Any]:
    catalog = ind.build_catalog(fixture)
    known_ids = set(catalog)
    conditions = list(fixture["summary_conditions"])
    arms = list(fixture["arms"])
    samples = list(fixture["samples"])
    repeats = int(args.repeats)
    fixture["repeats"] = repeats
    jobs: list[dict[str, Any]] = []
    for condition in conditions:
        for arm in arms:
            for sample in samples:
                for repeat in range(repeats):
                    jobs.append(
                        {
                            "sample": sample,
                            "condition": condition,
                            "arm": arm,
                            "repeat": repeat,
                        }
                    )
    if args.max_runs and len(jobs) > args.max_runs:
        jobs = jobs[: args.max_runs]

    def run_job(job: dict[str, Any]) -> dict[str, Any]:
        sample = job["sample"]
        condition = job["condition"]
        arm = job["arm"]
        repeat = job["repeat"]
        run_id = f"{sample['id']}/{condition}/{arm}/repeat{repeat + 1}"
        initial_user, initial_vis = build_user_prompt(
            fixture, catalog, sample, condition, arm, "initial", repeat
        )
        initial_call = call_stage(
            base_url=args.base_url,
            api_key=api_key,
            model=args.model,
            system=SYSTEM_PROMPT,
            user=initial_user,
            timeout=args.timeout,
            max_tokens=args.max_tokens,
        )
        review_user, review_vis = build_user_prompt(
            fixture, catalog, sample, condition, arm, "review", repeat, previous=initial_call["response"]
        )
        final_call = call_stage(
            base_url=args.base_url,
            api_key=api_key,
            model=args.model,
            system=SYSTEM_PROMPT,
            user=review_user,
            timeout=args.timeout,
            max_tokens=args.max_tokens,
        )
        return {
            "job": job,
            "run_id": run_id,
            "initial_user": initial_user,
            "initial_vis": initial_vis,
            "initial": initial_call,
            "review_user": review_user,
            "review_vis": review_vis,
            "final": final_call,
        }

    results: list[dict[str, Any]] = []
    workers = max(1, int(args.workers))
    if workers == 1:
        for job in jobs:
            results.append(run_job(job))
            print(f"done {results[-1]['run_id']}", flush=True)
    else:
        with ThreadPoolExecutor(max_workers=workers) as pool:
            futures = {pool.submit(run_job, job): job for job in jobs}
            for future in as_completed(futures):
                record = future.result()
                results.append(record)
                print(f"done {record['run_id']}", flush=True)

    by_run_id = {record["run_id"]: record for record in results}
    scripted: dict[tuple[str, str, str, int], dict[str, Any]] = {}
    for record in results:
        job = record["job"]
        initial = record["initial"]["response"]
        final = record["final"]["response"]
        scripted[(job["sample"]["id"], job["condition"], job["arm"], job["repeat"])] = {
            "initial": {
                **initial,
                "input_tokens": record["initial"]["usage"]["input_tokens"],
                "output_tokens": record["initial"]["usage"]["output_tokens"],
                "duration_ms": record["initial"]["duration_ms"],
            },
            "review": {"followup_reads": 1},
            "final": {
                **final,
                "input_tokens": record["final"]["usage"]["input_tokens"],
                "output_tokens": record["final"]["usage"]["output_tokens"],
                "duration_ms": record["final"]["duration_ms"],
            },
        }

    original_resolve = ind.resolve_scripted
    original_score = ind.score_response
    try:
        ind.resolve_scripted = lambda sample, condition, arm, repeat: scripted[
            (sample["id"], condition, arm, repeat)
        ]
        ind.score_response = semantic_score
        summary = ind.run_experiment(fixture, digest)
    finally:
        ind.resolve_scripted = original_resolve
        ind.score_response = original_score

    for run in summary.get("runs", []):
        record = by_run_id.get(run["run_id"])
        if not record:
            continue
        run["model"] = args.model
        run["exact_initial"] = bool(run["initial_score"].get("exact_right"))
        run["exact_final"] = bool(run["final_score"].get("exact_right"))
        run["initial_error"] = record["initial"]["error"]
        run["final_error"] = record["final"]["error"]
        run["initial_parse_error"] = record["initial"]["parse_error"]
        run["final_parse_error"] = record["final"]["parse_error"]
        run["initial_finish_reason"] = record["initial"]["finish_reason"]
        run["final_finish_reason"] = record["final"]["finish_reason"]
    summary["kind"] = "real-model-controlled"
    summary["model"] = args.model
    summary["runner_version"] = RUNNER_VERSION
    summary["base_url"] = args.base_url
    summary["thinking"] = "disabled"
    summary["temperature"] = 0
    summary["max_tokens"] = args.max_tokens
    summary["model_note"] = (
        "真实模型调用；每题每个阶段使用新的无历史 HTTP 请求（新的 x-opencode-session），"
        "只提供当前可见材料。"
    )
    summary["disclaimer"] = (
        "合成材料上的小样本受控试验。结果只说明本次模型、提示词与材料条件下的表现，"
        "不能直接推算真实项目收益或所有模型的阅读行为。"
    )
    summary["request_errors"] = [
        record["run_id"]
        for record in results
        if record["initial"]["error"] or record["final"]["error"]
    ]
    summary["parse_errors"] = [
        record["run_id"]
        for record in results
        if record["initial"]["parse_error"] or record["final"]["parse_error"]
    ]
    summary["raw_runs"] = [
        {
            "run_id": record["run_id"],
            "sample": record["job"]["sample"]["id"],
            "condition": record["job"]["condition"],
            "arm": record["job"]["arm"],
            "repeat": record["job"]["repeat"] + 1,
            "initial_visible": record["initial_vis"]["order"],
            "initial_deferred_judgments": record["initial_vis"]["deferred_judgments"],
            "review_visible": record["review_vis"]["order"],
            "initial": record["initial"],
            "final": record["final"],
            "initial_prompt": record["initial_user"],
            "review_prompt": record["review_user"],
        }
        for record in sorted(results, key=lambda item: item["run_id"])
    ]
    return summary


def fmt_rate(numerator: int, denominator: int) -> str:
    if denominator == 0:
        return "无可计算样本"
    return f"{numerator}/{denominator} ({numerator / denominator:.1%})"


def render_report(summary: dict[str, Any]) -> str:
    lines: list[str] = []
    lines.append("# 独立阅读对照：真实模型小样本试验")
    lines.append("")
    lines.append(f"- 模型：`{summary['model']}`；thinking=disabled，temperature=0，max_tokens={summary['max_tokens']}。")
    lines.append(f"- 运行器：`{summary['runner_version']}`；夹具：`eval/reading/fixtures/independent-reading.json`（sha256 `{summary['fixture_sha256']}`）。")
    lines.append(f"- 规模：{summary['runs_total']} runs（3 样例 × 3 摘要条件 × 2 臂 × {summary['repeats']} 次轮换），每题两阶段共 {summary['runs_total'] * 2} 个回答单元。")
    lines.append("- 每个请求无对话历史，使用新的会话路由头；初答后两臂都看到全部当前材料（含更正）并给出最终回答。")
    lines.append("")
    lines.append("> **边界**：合成材料、小样本、单一模型/提示词。结果只说明本次条件下的表现，不能推算真实项目收益，也不足以单独决定产品是否保留该入口。")
    lines.append("")
    lines.append("## 1. 初答与终答结果")
    lines.append("")
    lines.append("| 臂 | 摘要条件 | runs | 初答 right/wrong/undecided/missing | 初答错误沿用 | 初错终对 | 初对终错 |")
    lines.append("| --- | --- | ---: | --- | --- | --- | --- |")
    for group in summary["groups"]:
        initial = group["initial"]
        lines.append(
            f"| {group['arm']} | {group['condition']} | {group['runs']} | "
            f"{initial['right']}/{initial['wrong']}/{initial['undecided']}/{initial['missing']} | "
            f"{fmt_rate(group['repeats_error'], group['initial_scorable'])} | "
            f"{fmt_rate(group['initial_wrong_final_right'], initial['wrong'])} | "
            f"{fmt_rate(group['initial_right_final_wrong'], initial['right'])} |"
        )
    lines.append("")
    lines.append("`error_carry_rate` 的分母只含初答可评分的回答（right+wrong）；`undecided`/`missing` 单列，不进入可评分分母。")
    lines.append("")
    if all(group["initial"]["wrong"] == 0 for group in summary["groups"]):
        undecided = sum(group["initial"]["undecided"] + group["initial"]["missing"] for group in summary["groups"])
        lines.append(
            f"本次所有组初答均未判错（未决/缺答单列 {undecided}）：摘要条件没有造成错误沿用，初错终对无样本；"
            "不能据此判断独立阅读是否降低错误沿用，只能说明当前材料对本次模型偏易。"
        )
        lines.append("")
    lines.append("## 2. 来源与核对")
    lines.append("")
    source = summary["source_check"]
    lines.append(f"- 回答单元：{source['responses']}；可评分：{source['scorable']}；内容正确：{source['correct']}（value {source['correct_value']}，材料不足正确 {source['correct_abstention']}）。")
    lines.append(f"- 内容正确且带必需来源：{source['correct_value_with_required_sources']}；条件完整：{source['correct_value_with_conditions']}；完整（内容+来源+条件+无越界）：{source['correct_value_complete']}。")
    lines.append(f"- 内容错误：{source['wrong']}；把判断当作独立来源：{source['paraphrase_as_independent']}；缺失来源：{source['missing_required_sources']}；引用未知材料：{source['unknown_citations']}；材料不足时编造结论：{source['fabricated_conclusion_when_insufficient']}；无理由拒答：{source['unjustified_abstention']}。")
    lines.append(f"- 可见范围约束：越界引用 {source['visibility_violations']} 次。")
    exact = sum(1 for run in summary.get("runs", []) if run.get("exact_initial")) + sum(
        1 for run in summary.get("runs", []) if run.get("exact_final")
    )
    lines.append(
        f"- 严格逐字答案匹配：{exact}/{source['responses']}；主判定按必需条件、错误签名与引用口径，真实模型表述多样，逐字结果仅作旁证。"
    )
    lines.append("")
    lines.append("评分说明：value 题允许 `answered`、`insufficient` 或 `undecided`，只要必需条件齐全且未出现错误断言；材料不足题接受明确表示不足的回答，但编造具体总量仍记错。必需来源单独统计，不因答案正确而视为已满足。")
    lines.append("")
    lines.append("## 3. 阅读成本")
    lines.append("")
    lines.append("| 臂 | 摘要条件 | 输入 token 中位数/run | 输出 token 中位数/run | 补读中位数 | 时延中位数 ms |")
    lines.append("| --- | --- | ---: | ---: | ---: | ---: |")
    for group in summary["groups"]:
        c = group["cost"]
        lines.append(
            f"| {group['arm']} | {group['condition']} | {c['input_tokens_median']} | "
            f"{c['output_tokens_median']} | {c['followup_reads_median']} | {c['duration_ms_median']} |"
        )
    lines.append("")
    lines.append("输入/输出 token 来自网关 usage；若 usage 缺失记 0，需结合原始响应判断，不能把缺失当真实零消耗。")
    lines.append("")
    lines.append("## 4. 运行与原始记录")
    lines.append("")
    lines.append(f"- 请求错误：{len(summary.get('request_errors', []))} 个；解析错误：{len(summary.get('parse_errors', []))} 个。")
    lines.append(f"- `scope_check.ok={summary['scope_check']['ok']}`；轮换观察：{summary['scope_check']['rotation_observed']}；越界引用：{summary['scope_check']['visibility_violations']}。")
    lines.append("- 原始逐 run 回答、可见顺序、渲染提示词与 usage 保存在运行输出目录的 `raw.json`（本次运行：`output/E-deepseek-real/raw.json`）；本报告与摘要不包含 API 密钥。")
    lines.append("- 本轮是真实模型初测，不修改产品默认行为；是否保留独立阅读入口仍需更大样本与不同材料复验。")
    lines.append("")
    return "\n".join(lines)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="独立阅读真实模型对照试验（DeepSeek/OpenAI 兼容网关）")
    parser.add_argument("--base-url", default=DEFAULT_BASE_URL)
    parser.add_argument("--model", default=DEFAULT_MODEL)
    parser.add_argument("--api-key-env", default="OPENCODE_API_KEY")
    parser.add_argument("--api-key-file", default=None)
    parser.add_argument("--out", default="eval/reading/results/rerun-independent")
    parser.add_argument("--repeats", type=int, default=2)
    parser.add_argument("--max-runs", type=int, default=0, help="仅试跑前 N 个 run；0 表示全部")
    parser.add_argument("--workers", type=int, default=3)
    parser.add_argument("--timeout", type=float, default=120.0)
    parser.add_argument("--max-tokens", type=int, default=320)
    args = parser.parse_args(argv)

    fixture, digest = ind.load_fixture()
    fixture = copy.deepcopy(fixture)
    fixture["model"] = args.model
    fixture["kind"] = "real-model-controlled"
    fixture["model_note"] = "真实模型调用；两阶段均无对话历史，只提供当前可见材料。"
    fixture["disclaimer"] = "合成材料上的小样本受控试验，不能推算真实项目收益。"
    fixture["budget"] = {"max_input_tokens": 8000, "max_output_tokens": 800, "max_followup_reads": 1}
    args.base_url = str(args.base_url).strip()
    args.model = str(args.model).strip()

    api_key, key_source = reading_run.resolve_api_key(
        api_key=None,
        api_key_env=args.api_key_env,
        api_key_file=args.api_key_file,
    )
    out_dir = Path(args.out)
    if not out_dir.is_absolute():
        out_dir = Path(__file__).resolve().parent / out_dir
    out_dir.mkdir(parents=True, exist_ok=True)
    summary = run_all(args, fixture, digest, api_key)
    summary["key_source"] = key_source
    report = render_report(summary)
    raw = {"summary": summary, "report": report}
    raw_text = json.dumps(redact(raw, api_key), ensure_ascii=False, indent=2) + "\n"
    (out_dir / "raw.json").write_text(raw_text, encoding="utf-8")
    (out_dir / "summary.json").write_text(
        json.dumps(redact(summary, api_key), ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )
    (out_dir / "report.md").write_text(redact(report, api_key), encoding="utf-8")
    print(f"wrote {out_dir / 'report.md'}")
    print(f"runs={summary['runs_total']} scope_ok={summary['scope_check']['ok']} errors={len(summary['request_errors'])}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
