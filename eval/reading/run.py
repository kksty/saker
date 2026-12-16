#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""06 阅读实验重跑器（OpenAI 兼容 chat completions）。

按 docs/06-reading-context.md §5.3 从冻结夹具重建每次的材料：

    header
    <按 run.order 排列的 40 行，每行接同 ID 的 run.suffix>
    问题
    <run 对应的 questions，每题一行>

（夹具未保存原始请求的完整文本；这里是 §5.3 描述的拼接，重建出的材料会
逐次写入新结果 JSON，便于复核。）

用法示例（冒烟 2 次，不覆盖冻结夹具）：

    python eval/reading/run.py --variants 1 --groups D,E \\
        --out eval/reading/results/smoke-sample1-DE.json
    python eval/reading/score.py --sample eval/reading/results/smoke-sample1-DE.json

密钥只从环境变量 / 密钥文件 / 参数读入进程内存：
- 默认读环境变量 OPENAI_API_KEY（可用 --api-key-env 改名）；
- 或 --api-key-file PATH（读第一行非空文本）；
- 或 --api-key VALUE（会出现在进程参数/历史里，不推荐）。
密钥绝不写入结果 JSON、stdout、stderr 或错误信息；请求体记录不含
Authorization 头。--dry-run 不联网、不需要密钥。

本脚本不修改冻结夹具；--out 指向夹具会被拒绝。默认只跑所选子集，
完整重跑 30 次会消耗真实 Token，由调用方自行决定。
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import re
import sys
import time
import urllib.error
import urllib.request
import uuid
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

from score import (  # 同目录的固定评分器；只复用常量、装载/展示与归一化辅助
    FIXTURE_PATH,
    GROUP_ORDER,
    QUESTION_IDS,
    SampleError,
    display_path,
    load_sample,
)

HERE = Path(__file__).resolve().parent
DEFAULT_OUT_DIR = HERE / "results"
DEFAULT_BASE_URL = "https://opencode.ai/inference/go/openai/v1"
DEFAULT_KEY_ENV = "OPENAI_API_KEY"
RUNNER_VERSION = "saker.eval.reading.runner/1"
RUNS_SCHEMA = "saker.eval.reading.runs/1"
QUESTION_HEADER = "问题"
MATERIAL_RECONSTRUCTION = {
    "source": "docs/06-reading-context.md §5.3",
    "format": "header\\n<order 中每行 lines[id]+suffix[id]>\\n问题\\n<questions 原文>",
    "note": "夹具未保存原始完整请求文本；本运行器按 §5.3 描述重建并把每次实际材料写入结果，"
            "因此新 run 的 prompt Token 与旧记录不必逐字节一致。",
}
THINKING_MODES = ("disabled", "enabled", "omit")


class RunError(Exception):
    """参数、选择或输出保护条件不满足。"""


# ---------------------------------------------------------------------------
# 材料与请求
# ---------------------------------------------------------------------------

def build_material(header: str, variant: dict, run: dict) -> str:
    """按 §5.3 重建一次材料；顺序、suffix、questions 全部来自该 run/变体。"""
    lines = variant["lines"]
    order = run.get("order")
    questions = variant.get("questions")
    suffix = run.get("suffix") or {}
    if not isinstance(order, list) or not isinstance(questions, (list, str)):
        raise RunError(f"样本 {variant.get('sample')} 缺少 order 或 questions")
    parts: list[str] = [header]
    for row_id in order:
        if row_id not in lines:
            raise RunError(f"样本 {variant.get('sample')} 的 order 引用了不存在的行 {row_id}")
        parts.append(lines[row_id] + (suffix.get(row_id, "") if isinstance(suffix, dict) else ""))
    parts.append(QUESTION_HEADER)
    if isinstance(questions, str):
        # The frozen 06 fixture stores all questions in one string (some
        # separated only by spaces); a future fixture may use one item per
        # line. Both are appended verbatim after the 问题 line.
        parts.append(questions)
    else:
        parts.extend(str(q) for q in questions)
    return "\n".join(parts)


def build_payload(*, model: str, material: str, temperature: float, max_tokens: int,
                  thinking_mode: str, thinking_json: str | None = None) -> dict:
    """构造 chat completions 请求体（不含密钥/请求头）。"""
    payload: dict[str, Any] = {
        "model": model,
        "messages": [{"role": "user", "content": material}],
        "temperature": temperature,
        "max_tokens": max_tokens,
    }
    if thinking_json is not None and str(thinking_json).strip() != "":
        try:
            value = json.loads(thinking_json)
        except json.JSONDecodeError as exc:
            raise RunError(f"--thinking-json 不是合法 JSON：{exc}") from exc
        if value is not None:
            payload["thinking"] = value
    elif thinking_mode == "disabled":
        payload["thinking"] = {"type": "disabled"}
    elif thinking_mode == "enabled":
        payload["thinking"] = {"type": "enabled"}
    elif thinking_mode == "omit":
        pass
    else:
        raise RunError(f"未知 thinking 模式：{thinking_mode}")
    return payload


# ---------------------------------------------------------------------------
# 密钥与 HTTP
# ---------------------------------------------------------------------------

def resolve_api_key(*, api_key: str | None = None, api_key_env: str = DEFAULT_KEY_ENV,
                    api_key_file: str | None = None) -> tuple[str, str]:
    """返回 (密钥, 来源说明)。来源说明只写位置，不返回值；错误信息也不含密钥。"""
    if api_key:
        return api_key.strip(), "argument:--api-key"
    if api_key_file:
        path = Path(api_key_file)
        try:
            lines = path.read_text(encoding="utf-8-sig").splitlines()
        except OSError as exc:
            raise RunError(f"无法读取密钥文件 {display_path(path)}：{exc}") from exc
        for line in lines:
            candidate = line.strip()
            if candidate:
                return candidate, f"file:{display_path(path)}"
        raise RunError(f"密钥文件 {display_path(path)} 为空")
    env_name = api_key_env or DEFAULT_KEY_ENV
    value = os.environ.get(env_name, "").strip()
    if value:
        return value, f"env:{env_name}"
    raise RunError(
        f"未提供密钥：请设置环境变量 {env_name}，或使用 --api-key-file（推荐）/ --api-key。"
    )


def _redact(value: Any, secret: str) -> Any:
    """把密钥若意外出现在字符串中则替换掉；不改变非字符串结构。"""
    if not secret:
        return value
    if isinstance(value, str):
        return value.replace(secret, "[redacted]")
    if isinstance(value, list):
        return [_redact(item, secret) for item in value]
    if isinstance(value, dict):
        return {key: _redact(item, secret) for key, item in value.items()}
    return value


def call_gateway(base_url: str, api_key: str, payload: dict, *, timeout: float) -> dict:
    """POST /chat/completions。返回 {status, raw, json, error}，不抛网络异常。

    请求头（含 Authorization）只在本次调用内使用，不返回、不记录。
    测试可替换/打桩本函数，无需真实网络。
    """
    url = base_url.rstrip("/") + "/chat/completions"
    data = json.dumps(payload, ensure_ascii=False).encode("utf-8")
    request = urllib.request.Request(
        url,
        data=data,
        method="POST",
        headers={
            "Content-Type": "application/json",
            "Accept": "application/json",
            "Authorization": f"Bearer {api_key}",
            "User-Agent": RUNNER_VERSION,
            # OpenCode Go rejects requests without this routing header
            # ("MissingSessionID"); other compatible providers ignore it.
            "x-opencode-session": "reading-eval-" + uuid.uuid4().hex[:12],
        },
    )
    status: int | None = None
    raw = ""
    error: str | None = None
    try:
        with urllib.request.urlopen(request, timeout=timeout) as response:
            status = int(getattr(response, "status", 200))
            raw = response.read().decode("utf-8", "replace")
    except urllib.error.HTTPError as exc:
        status = int(exc.code)
        try:
            raw = exc.read().decode("utf-8", "replace") if exc.fp else ""
        except Exception:
            raw = ""
        error = f"HTTP {status}"
    except urllib.error.URLError as exc:
        error = f"URLError: {exc.reason}"
    except (TimeoutError, OSError) as exc:
        error = f"{type(exc).__name__}: {exc}"
    parsed = None
    if raw:
        try:
            parsed = json.loads(raw)
        except json.JSONDecodeError:
            parsed = None
    if error is None and parsed is None:
        error = "网关响应不是合法 JSON"
    return {"status": status, "raw": raw, "json": parsed, "error": error}


# ---------------------------------------------------------------------------
# 响应解析
# ---------------------------------------------------------------------------

def _content_text(content: Any) -> str | None:
    if isinstance(content, str):
        return content
    if isinstance(content, list):
        parts: list[str] = []
        for item in content:
            if isinstance(item, str):
                parts.append(item)
            elif isinstance(item, dict) and isinstance(item.get("text"), str):
                parts.append(item["text"])
        return "".join(parts)
    return None


def parse_model_answer(content: Any) -> tuple[dict, str | None]:
    """把模型输出解析为 {Q1..Q8: [...]}；解析失败返回 ({}, 原因)。

    只接受 JSON 对象（可带 ```json 代码围栏或前后少量文字）；键名 Q1..Q8
    大小写不敏感；标量答案包成单元素数组（来源为空）；其它类型原样保留，
    由 score.py 标记格式异常。
    """
    text = _content_text(content)
    if text is None or not text.strip():
        return {}, "响应 content 为空或不是文本"
    text = text.strip()
    fence = re.match(r"^```(?:json)?\s*(.*?)\s*```$", text, re.DOTALL | re.IGNORECASE)
    if fence:
        text = fence.group(1).strip()
    parsed: Any = None
    try:
        parsed = json.loads(text)
    except json.JSONDecodeError:
        start = text.find("{")
        end = text.rfind("}")
        if start != -1 and end > start:
            try:
                parsed = json.loads(text[start:end + 1])
            except json.JSONDecodeError as exc:
                return {}, f"模型输出不是合法 JSON：{exc}"
        else:
            return {}, "模型输出中找不到 JSON 对象"
    if not isinstance(parsed, dict):
        return {}, "模型输出不是 JSON 对象"
    normalized = {str(key).strip().upper(): value for key, value in parsed.items()}
    answer: dict[str, Any] = {}
    for q in QUESTION_IDS:
        if q not in normalized:
            continue
        value = normalized[q]
        if isinstance(value, list):
            answer[q] = value
        elif isinstance(value, (str, int, float)):
            answer[q] = [value]
        else:
            answer[q] = value
    return answer, None


def extract_usage(response_json: Any) -> dict | None:
    if not isinstance(response_json, dict):
        return None
    usage = response_json.get("usage")
    if not isinstance(usage, dict):
        return None
    result: dict[str, Any] = {}
    for key in ("prompt_tokens", "completion_tokens", "total_tokens"):
        if key in usage:
            result[key] = usage[key]
    return result


def extract_finish_reason(response_json: Any) -> Any:
    try:
        return response_json["choices"][0].get("finish_reason")
    except (KeyError, IndexError, TypeError):
        return None


# ---------------------------------------------------------------------------
# 选择与输出
# ---------------------------------------------------------------------------

def _parse_selection(value: str | None, available: list[str], kind: str) -> list[str]:
    if value is None or value.strip() in ("", "all"):
        return list(available)
    wanted = [item.strip() for item in value.split(",") if item.strip()]
    unknown = [item for item in wanted if item not in available]
    if unknown:
        raise RunError(f"未知{kind}：{', '.join(unknown)}；可选：{', '.join(available)}")
    return [item for item in available if item in wanted]


def _default_out_path() -> Path:
    stamp = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%SZ")
    return DEFAULT_OUT_DIR / f"rerun-{stamp}.json"


def _resolve_out_path(raw: str | None) -> Path:
    if raw is None or raw == "":
        return _default_out_path()
    path = Path(raw)
    if path.exists() and path.is_dir():
        return path / f"rerun-{datetime.now(timezone.utc).strftime('%Y%m%dT%H%M%SZ')}.json"
    if raw.endswith("/") or raw.endswith("\\"):
        return path / f"rerun-{datetime.now(timezone.utc).strftime('%Y%m%dT%H%M%SZ')}.json"
    return path


def _guard_out_path(out_path: Path, fixture_path: Path, *, force: bool) -> None:
    out_resolved = out_path.resolve()
    for protected in {fixture_path.resolve(), FIXTURE_PATH.resolve()}:
        if out_resolved == protected:
            raise RunError("--out 不能指向冻结夹具；请把新结果写到其它路径（如 eval/reading/results/）")
    if out_resolved.exists() and not force:
        raise RunError(f"输出文件已存在：{display_path(out_path)}；用 --force 覆盖或换一个路径")


def _sha256_text(text: str) -> str:
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


def _thinking_mode_from_fixture(data: dict) -> str:
    recorded = str(data.get("thinking", "")).strip().lower()
    if recorded in ("disabled", "enabled"):
        return recorded
    return "omit"


def _run_one(*, variant: dict, group: str, fixture_run: dict, data: dict, material: str,
             payload: dict, base_url: str, api_key: str | None, timeout: float,
             dry_run: bool) -> dict:
    """执行（或 dry-run 规划）一次 run，返回写进新结果 runs[group] 的对象。"""
    record: dict[str, Any] = {
        "order": fixture_run.get("order"),
        "suffix": fixture_run.get("suffix") or {},
        "expected": fixture_run.get("expected"),
        "material": material,
        "material_sha256": _sha256_text(material),
        "request": payload,
    }
    if dry_run:
        record["dry_run"] = True
        return record

    started = time.perf_counter()
    outcome = call_gateway(base_url, api_key or "", payload, timeout=timeout)
    elapsed = round(time.perf_counter() - started, 3)
    raw = outcome.get("raw") or ""
    response_json = outcome.get("json")
    error = outcome.get("error")
    answer: dict = {}
    parse_error: str | None = None
    content: Any = None
    if error is None:
        content = _content_text(
            ((response_json or {}).get("choices") or [{}])[0].get("message", {}).get("content")
            if isinstance(response_json, dict) else None
        )
        if content is None:
            for choice in ((response_json or {}).get("choices") or []) if isinstance(response_json, dict) else []:
                if isinstance(choice, dict):
                    content = _content_text(choice.get("message", {}).get("content"))
                    if content is not None:
                        break
        answer, parse_error = parse_model_answer(content)
        if parse_error:
            error = parse_error
    record.update({
        "answer": answer,
        "usage": extract_usage(response_json) if error is None or response_json else None,
        "seconds": elapsed,
        "http_status": outcome.get("status"),
        "finish_reason": extract_finish_reason(response_json),
        "response": response_json if response_json is not None else raw,
        "error": error,
        "parse_error": parse_error,
    })
    return record


def _write_json(path: Path, data: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def main(argv: list[str] | None = None) -> int:
    for stream in (sys.stdout, sys.stderr):
        try:
            stream.reconfigure(encoding="utf-8", errors="replace")
        except Exception:
            pass

    parser = argparse.ArgumentParser(
        description="重建 06 阅读实验材料并调用 OpenAI 兼容接口；新结果另存，不修改冻结夹具。",
    )
    parser.add_argument("--fixture", default=str(FIXTURE_PATH), help="冻结夹具路径")
    parser.add_argument("--out", default=None,
                        help="新结果 JSON 路径（默认 eval/reading/results/rerun-<UTC>.json）；不能指向夹具")
    parser.add_argument("--force", action="store_true", help="允许覆盖已存在的 --out 文件")
    parser.add_argument("--variants", default="all", help="变体 sample 列表，如 1,3；默认全部")
    parser.add_argument("--groups", default="all", help="组列表，如 A,B,C,D,E；默认全部")
    parser.add_argument("--base-url", default=DEFAULT_BASE_URL,
                        help=f"OpenAI 兼容网关根地址（默认 {DEFAULT_BASE_URL}）")
    parser.add_argument("--model", default=None, help="模型名（默认沿用夹具 model）")
    parser.add_argument("--temperature", type=float, default=None, help="默认沿用夹具 temperature")
    parser.add_argument("--max-tokens", type=int, default=None, help="默认沿用夹具 max_tokens")
    parser.add_argument("--thinking", choices=THINKING_MODES, default=None,
                        help="thinking 兼容参数：disabled（默认沿用夹具记录）/enabled/omit")
    parser.add_argument("--thinking-json", default=None,
                        help="自定义 thinking 字段 JSON（覆盖 --thinking），如 '{\"type\":\"disabled\"}'")
    parser.add_argument("--api-key-env", default=DEFAULT_KEY_ENV,
                        help=f"从该环境变量读密钥（默认 {DEFAULT_KEY_ENV}）")
    parser.add_argument("--api-key-file", default=None, help="从文件第一行非空文本读密钥（推荐）")
    parser.add_argument("--api-key", default=None, help="直接传密钥（会出现在进程参数/历史中，不推荐）")
    parser.add_argument("--timeout", type=float, default=120.0, help="单次请求超时秒数")
    parser.add_argument("--dry-run", action="store_true", help="只重建材料与请求体，不联网、不需要密钥")
    parser.add_argument("--print-material", action="store_true", help="在 stdout 打印每次重建的材料")
    args = parser.parse_args(argv)

    try:
        fixture_path = Path(args.fixture)
        data = load_sample(fixture_path)
        fixture_sha = hashlib.sha256(fixture_path.read_bytes()).hexdigest()

        variants = data["variants"]
        sample_ids = [str(v.get("sample", i + 1)) for i, v in enumerate(variants)]
        variant_map = {str(v.get("sample", i + 1)): v for i, v in enumerate(variants)}
        selected_samples = _parse_selection(args.variants, sample_ids, "变体")

        all_groups: set[str] = set()
        for variant in variants:
            all_groups.update((variant.get("runs") or {}).keys())
        available_groups = ([g for g in GROUP_ORDER if g in all_groups]
                            + sorted(g for g in all_groups if g not in GROUP_ORDER))
        selected_groups = _parse_selection(args.groups, available_groups, "组")

        model = args.model if args.model is not None else str(data.get("model", ""))
        temperature = float(args.temperature if args.temperature is not None else data.get("temperature", 0))
        max_tokens = int(args.max_tokens if args.max_tokens is not None else data.get("max_tokens", 1100))
        thinking_mode = args.thinking if args.thinking is not None else _thinking_mode_from_fixture(data)

        # 先整体构造计划，参数/材料错误在发任何请求前失败。
        plan: list[dict] = []
        for sample_id in selected_samples:
            variant = variant_map[sample_id]
            for group in selected_groups:
                run = (variant.get("runs") or {}).get(group)
                if not isinstance(run, dict):
                    raise RunError(f"样本 {sample_id} 没有组 {group} 的 run")
                material = build_material(str(data.get("header", "")), variant, run)
                payload = build_payload(
                    model=model, material=material, temperature=temperature,
                    max_tokens=max_tokens, thinking_mode=thinking_mode,
                    thinking_json=args.thinking_json,
                )
                plan.append({
                    "sample": sample_id, "group": group, "variant": variant,
                    "fixture_run": run, "material": material, "payload": payload,
                })

        out_path = _resolve_out_path(args.out)
        if not args.dry_run:
            _guard_out_path(out_path, fixture_path, force=args.force)
            api_key, key_source = resolve_api_key(
                api_key=args.api_key, api_key_env=args.api_key_env, api_key_file=args.api_key_file,
            )
        else:
            api_key, key_source = None, None

        started_at = datetime.now(timezone.utc).isoformat(timespec="seconds")
        results_by_variant: dict[str, dict] = {}
        requests_log: list[dict] = []
        failed = 0
        for index, item in enumerate(plan, start=1):
            record = _run_one(
                variant=item["variant"], group=item["group"], fixture_run=item["fixture_run"],
                data=data, material=item["material"], payload=item["payload"],
                base_url=args.base_url, api_key=api_key, timeout=args.timeout,
                dry_run=args.dry_run,
            )
            if api_key:
                record = _redact(record, api_key)
            sample_id, group = item["sample"], item["group"]
            entry = results_by_variant.setdefault(sample_id, {
                "sample": item["variant"].get("sample", sample_id),
                "lines": item["variant"].get("lines"),
                "questions": item["variant"].get("questions"),
                "required_sources": item["variant"].get("required_sources"),
                "runs": {},
            })
            entry["runs"][group] = record
            if args.dry_run:
                print(f"[dry-run {index}/{len(plan)}] 样本 {sample_id} 组 {group}：材料 "
                      f"{len(item['material'].splitlines())} 行 / {len(item['material'])} 字符，"
                      f"sha256 {record['material_sha256'][:12]}…；请求字段 {sorted(item['payload'].keys())}")
                if args.print_material:
                    print("----- material -----")
                    print(item["material"])
                    print("--------------------")
            else:
                if record.get("error"):
                    failed += 1
                    print(f"[{index}/{len(plan)}] 样本 {sample_id} 组 {group}：失败（{record['error']}）")
                else:
                    answered = len(record.get("answer") or {})
                    print(f"[{index}/{len(plan)}] 样本 {sample_id} 组 {group}："
                          f"HTTP {record.get('http_status')}，{record.get('seconds')}s，"
                          f"解析 {answered}/8 题")
            requests_log.append({
                "variant": item["variant"].get("sample", sample_id),
                "group": group,
                "request": item["payload"],
                "http_status": record.get("http_status"),
                "seconds": record.get("seconds"),
                "error": record.get("error"),
            })

        out_variants = []
        for sample_id in selected_samples:
            entry = results_by_variant.get(sample_id)
            if entry is None:
                continue
            # 保持组顺序：先按夹具中该变体的 runs 顺序。
            fixture_order = list((variant_map[sample_id].get("runs") or {}).keys())
            ordered_runs = {g: entry["runs"][g] for g in fixture_order if g in entry["runs"]}
            entry["runs"] = ordered_runs
            out_variants.append(entry)

        output = {
            "schema": RUNS_SCHEMA,
            "runner": {
                "name": "eval/reading/run.py",
                "version": RUNNER_VERSION,
                "started_at": started_at,
                "dry_run": bool(args.dry_run),
                "base_url": args.base_url,
                "thinking_mode": thinking_mode,
                "thinking_param": plan[0]["payload"].get("thinking") if plan else None,
                "key_source": key_source,
                "material_reconstruction": MATERIAL_RECONSTRUCTION,
            },
            "fixture": {"path": display_path(fixture_path), "sha256": fixture_sha},
            "date": data.get("date"),
            "model": model,
            "temperature": temperature,
            "max_tokens": max_tokens,
            "thinking": thinking_mode,
            "header": data.get("header"),
            "variants": out_variants,
            "run_status": {
                "requested": len(plan),
                "succeeded": len(plan) - failed if not args.dry_run else 0,
                "failed": failed,
                "dry_run": bool(args.dry_run),
            },
        }

        serialized = json.dumps(output, ensure_ascii=False, indent=2) + "\n"
        if api_key and len(api_key) >= 8 and api_key in serialized:
            raise RunError("检测到密钥文本出现在输出中，已中止写入（结果未落盘）")
        _write_json(out_path, output)
        print(f"[已写入] {display_path(out_path)}"
              + ("（dry-run 请求计划，不能直接用于 score.py）" if args.dry_run else ""))
        if args.dry_run:
            return 0
        return 0 if failed == 0 else 1
    except (RunError, SampleError, OSError, json.JSONDecodeError) as exc:
        print(f"错误：{exc}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
