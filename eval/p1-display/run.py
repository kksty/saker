#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""P1 展示评估的可选重跑器（OpenAI 兼容 chat completions）。

按 eval/p1-display/fixtures/p1-display-fixture.json 的固定材料与问题重建每次
请求；新结果另存，不修改冻结夹具，也不碰 eval/reading 的历史结果。

- `--dry-run`：不联网、不需要密钥，写出请求计划（材料 + 问题 + 请求字段）；
  可交给 score.py 做材料检查，但不会评分。
- 真实重跑必须显式提供密钥：环境变量（默认 OPENAI_API_KEY）、`--api-key-file`
  或 `--api-key`（不推荐）。密钥只进进程内存，不打印、不写入结果/日志；
  没有密钥时打印 skip 并退出 3，不联网、不写文件。
- 缺省模型/参数沿用夹具：deepseek-v4.1-flash、temperature 0、max_tokens 1100、
  thinking disabled；默认 OpenCode Go 网关。

结果不能视为已完成的真实模型 P1 复验：无密钥时保持未测。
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

from score import (  # 同目录固定评分器；只复用装载/展示/结构辅助
    FIXTURE_PATH,
    GROUP_ORDER,
    PROJECTION_SOURCE_PATH,
    SampleError,
    _sha256_file,
    display_path,
    load_fixture,
)

HERE = Path(__file__).resolve().parent
DEFAULT_OUT_DIR = HERE / "results"
DEFAULT_BASE_URL = "https://opencode.ai/inference/go/openai/v1"
DEFAULT_KEY_ENV = "OPENAI_API_KEY"
RUNNER_VERSION = "saker.eval.p1-display.runner/1"
RUNS_SCHEMA = "saker.eval.p1-display.runs/1"
QUESTION_HEADER = "问题"
THINKING_MODES = ("disabled", "enabled", "omit")

# 只约束模型输出格式，不透露任何答案或材料之外的判断。
ANSWER_INSTRUCTION = (
    "请只输出一个 JSON 对象，不要附加解释或 Markdown 之外的文字。"
    "键为题目编号；值为数组：[答案, 来源ID, ...]。"
    "答案按题面要求的格式写（记录 ID / MM-DD / 数字 / 简短文字 / 是或否）；"
    "来源写材料中出现的记录 ID 或 record_id（例如 f_xxx、notebook:commander@v1、in_review#note[0]）。"
    "没有可引来源时只写答案。"
)


class RunError(Exception):
    """参数、选择或输出保护条件不满足。"""


class KeyMissing(RunError):
    """没有提供密钥：真实重跑跳过，不联网、不写结果。"""


# ---------------------------------------------------------------------------
# 材料与请求
# ---------------------------------------------------------------------------

def build_prompt(run: dict) -> str:
    """把固定材料与该组的问题拼成一次阅读请求的 user 内容。"""
    material = str(run.get("material", "")).rstrip()
    questions = run.get("questions")
    if not isinstance(questions, list) or not questions:
        raise RunError("run 缺少 questions 列表")
    lines = [material, "", QUESTION_HEADER]
    for q in questions:
        if isinstance(q, dict):
            lines.append(f"{q.get('id', '')} {q.get('text', '')}".rstrip())
        else:
            lines.append(str(q))
    lines.extend(["", ANSWER_INSTRUCTION])
    return "\n".join(lines)


def build_payload(*, model: str, prompt: str, temperature: float, max_tokens: int,
                  thinking_mode: str, thinking_json: str | None = None) -> dict:
    payload: dict[str, Any] = {
        "model": model,
        "messages": [{"role": "user", "content": prompt}],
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
    """返回 (密钥, 来源说明)。来源说明只写位置；错误信息不含密钥。"""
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
    raise KeyMissing(
        f"未提供密钥（环境变量 {env_name} 未设置，也未给 --api-key-file/--api-key）"
    )


def _redact(value: Any, secret: str) -> Any:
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
    """
    url = base_url.rstrip("/") + "/chat/completions"
    body = json.dumps(payload, ensure_ascii=False).encode("utf-8")
    request = urllib.request.Request(url, data=body, method="POST", headers={
        "Content-Type": "application/json",
        "Authorization": "Bearer " + api_key,
        # OpenCode Go sits behind Cloudflare, which rejects the default
        # Python-urllib User-Agent with 403/1010. Use the same client identity
        # as the harness and the P4 real-model runner.
        "User-Agent": "cyber-harness/0.x",
        "x-opencode-session": "p1-display-" + uuid.uuid4().hex,
    })
    try:
        with urllib.request.urlopen(request, timeout=timeout) as response:
            raw = response.read().decode("utf-8", errors="replace")
            status = response.status
    except urllib.error.HTTPError as exc:
        raw = exc.read().decode("utf-8", errors="replace") if exc.fp else ""
        return {"status": exc.code, "raw": raw, "json": _try_json(raw), "error": f"HTTP {exc.code}"}
    except Exception as exc:  # noqa: BLE001 - network errors must be recorded, not raised
        return {"status": None, "raw": "", "json": None, "error": f"{type(exc).__name__}: {exc}"}
    parsed = _try_json(raw)
    if not isinstance(parsed, dict):
        return {"status": status, "raw": raw, "json": None, "error": "响应不是 JSON 对象"}
    return {"status": status, "raw": raw, "json": parsed, "error": None}


def _try_json(raw: str) -> Any:
    try:
        return json.loads(raw)
    except (json.JSONDecodeError, TypeError):
        return None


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


def parse_model_answer(content: Any, allowed_ids: list[str]) -> tuple[dict, str | None]:
    """把模型输出解析为该组题号 -> 答案值；解析失败返回 ({}, 原因)。"""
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
    for q in allowed_ids:
        key = q.upper()
        if key not in normalized:
            continue
        value = normalized[key]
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
    return {key: usage[key] for key in ("prompt_tokens", "completion_tokens", "total_tokens") if key in usage}


def extract_finish_reason(response_json: Any) -> Any:
    try:
        return response_json["choices"][0].get("finish_reason")
    except (KeyError, IndexError, TypeError):
        return None


# ---------------------------------------------------------------------------
# 路径与运行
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
    for protected in {fixture_path.resolve(), FIXTURE_PATH.resolve(), PROJECTION_SOURCE_PATH.resolve()}:
        if out_resolved == protected:
            raise RunError("--out 不能指向冻结夹具/投影来源；请把新结果写到 eval/p1-display/results/ 等独立路径")
    if out_resolved.exists() and not force:
        raise RunError(f"输出文件已存在：{display_path(out_path)}；用 --force 覆盖或换一个路径")


def _sha256_text(text: str) -> str:
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


def _thinking_mode_from_fixture(data: dict) -> str:
    recorded = str(data.get("thinking", "")).strip().lower()
    if recorded in ("disabled", "enabled"):
        return recorded
    return "omit"


def _run_one(*, run: dict, prompt: str, payload: dict, base_url: str, api_key: str | None,
             timeout: float, dry_run: bool) -> dict:
    record: dict[str, Any] = {
        "material": run.get("material"),
        "material_sha256": _sha256_text(str(run.get("material", ""))),
        "prompt": prompt,
        "request": payload,
    }
    if dry_run:
        record["dry_run"] = True
        return record

    started = time.perf_counter()
    outcome = call_gateway(base_url, api_key or "", payload, timeout=timeout)
    elapsed = round(time.perf_counter() - started, 3)
    response_json = outcome.get("json")
    raw = outcome.get("raw") or ""
    error = outcome.get("error")
    answer: dict = {}
    parse_error: str | None = None
    if error is None:
        content = _content_text(
            ((response_json or {}).get("choices") or [{}])[0].get("message", {}).get("content")
            if isinstance(response_json, dict) else None
        )
        if content is None and isinstance(response_json, dict):
            for choice in response_json.get("choices") or []:
                if isinstance(choice, dict):
                    content = _content_text(choice.get("message", {}).get("content"))
                    if content is not None:
                        break
        allowed = [q["id"] if isinstance(q, dict) else str(q) for q in (run.get("questions") or [])]
        answer, parse_error = parse_model_answer(content, allowed)
        if parse_error:
            error = parse_error
    record.update({
        "answer": answer,
        "usage": extract_usage(response_json),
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
        description="P1 展示评估：重建固定材料与问题并可选调用 OpenAI 兼容接口；新结果另存，不修改冻结夹具。",
    )
    parser.add_argument("--fixture", default=str(FIXTURE_PATH), help="冻结夹具路径")
    parser.add_argument("--out", default=None,
                        help="新结果 JSON 路径（默认 eval/p1-display/results/rerun-<UTC>.json）；不能指向夹具")
    parser.add_argument("--force", action="store_true", help="允许覆盖已存在的 --out 文件")
    parser.add_argument("--variants", default="all", help="变体 sample 列表，如 1,3；默认全部")
    parser.add_argument("--groups", default="all", help="组列表，如 S,O；默认全部")
    parser.add_argument("--base-url", default=DEFAULT_BASE_URL,
                        help=f"OpenAI 兼容网关根地址（默认 {DEFAULT_BASE_URL}）")
    parser.add_argument("--model", default=None, help="模型名（默认沿用夹具 model）")
    parser.add_argument("--temperature", type=float, default=None, help="默认沿用夹具 temperature")
    parser.add_argument("--max-tokens", type=int, default=None, help="默认沿用夹具 max_tokens")
    parser.add_argument("--thinking", choices=THINKING_MODES, default=None,
                        help="thinking 兼容参数：disabled（默认沿用夹具记录）/enabled/omit")
    parser.add_argument("--thinking-json", default=None, help="自定义 thinking 字段 JSON")
    parser.add_argument("--api-key-env", default=DEFAULT_KEY_ENV,
                        help=f"从该环境变量读密钥（默认 {DEFAULT_KEY_ENV}）")
    parser.add_argument("--api-key-file", default=None, help="从文件第一行非空文本读密钥（推荐）")
    parser.add_argument("--api-key", default=None, help="直接传密钥（会出现在进程参数/历史中，不推荐）")
    parser.add_argument("--timeout", type=float, default=120.0, help="单次请求超时秒数")
    parser.add_argument("--dry-run", action="store_true", help="只重建材料与请求体，不联网、不需要密钥")
    parser.add_argument("--print-material", action="store_true", help="仅在 --dry-run 时打印每次请求的完整 prompt")
    args = parser.parse_args(argv)

    try:
        fixture_path = Path(args.fixture)
        data = load_fixture(fixture_path)
        fixture_sha = _sha256_file(fixture_path)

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
        if args.print_material and not args.dry_run:
            raise RunError("--print-material 只在 --dry-run 时可用（真实重跑不打印请求材料）")

        plan: list[dict] = []
        for sample_id in selected_samples:
            variant = variant_map[sample_id]
            for group in selected_groups:
                run = (variant.get("runs") or {}).get(group)
                if not isinstance(run, dict):
                    raise RunError(f"样本 {sample_id} 没有组 {group} 的 run")
                prompt = build_prompt(run)
                payload = build_payload(
                    model=model, prompt=prompt, temperature=temperature, max_tokens=max_tokens,
                    thinking_mode=thinking_mode, thinking_json=args.thinking_json,
                )
                plan.append({"sample": sample_id, "group": group, "run": run, "prompt": prompt, "payload": payload})

        out_path = _resolve_out_path(args.out)
        _guard_out_path(out_path, fixture_path, force=args.force)
        if not args.dry_run:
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
                run=item["run"], prompt=item["prompt"], payload=item["payload"],
                base_url=args.base_url, api_key=api_key, timeout=args.timeout,
                dry_run=args.dry_run,
            )
            if api_key:
                record = _redact(record, api_key)
            sample_id, group = item["sample"], item["group"]
            entry = results_by_variant.setdefault(sample_id, {
                "sample": item["run"].get("sample", sample_id),
                "ids": variant_map[sample_id].get("ids"),
                "runs": {},
            })
            entry["runs"][group] = record
            if args.dry_run:
                print(f"[dry-run {index}/{len(plan)}] 样本 {sample_id} 组 {group}：材料 "
                      f"{len(str(item['run'].get('material', '')).splitlines())} 行 / "
                      f"{len(item['prompt'])} 字符 prompt，sha256 {record['material_sha256'][:12]}…；"
                      f"请求字段 {sorted(item['payload'].keys())}")
                if args.print_material:
                    print("----- prompt -----")
                    print(item["prompt"])
                    print("------------------")
            else:
                if record.get("error"):
                    failed += 1
                    print(f"[{index}/{len(plan)}] 样本 {sample_id} 组 {group}：失败（{record['error']}）")
                else:
                    answered = len([q for q in (item["run"].get("questions") or [])
                                    if (q["id"] if isinstance(q, dict) else str(q)) in (record.get("answer") or {})])
                    total_q = len(item["run"].get("questions") or [])
                    print(f"[{index}/{len(plan)}] 样本 {sample_id} 组 {group}："
                          f"HTTP {record.get('http_status')}，{record.get('seconds')}s，解析 {answered}/{total_q} 题")
            requests_log.append({
                "variant": sample_id, "group": group, "request": item["payload"],
                "http_status": record.get("http_status"), "seconds": record.get("seconds"),
                "error": record.get("error"),
            })

        out_variants = []
        for sample_id in selected_samples:
            entry = results_by_variant.get(sample_id)
            if entry is None:
                continue
            fixture_order = list((variant_map[sample_id].get("runs") or {}).keys())
            ordered_runs: dict[str, dict] = {}
            for group in fixture_order:
                if group not in entry["runs"]:
                    continue
                original_run = variant_map[sample_id]["runs"][group]
                merged = dict(original_run)  # 保留 material/questions/expected/required_sources/checks/clock_decoys
                merged.update(entry["runs"][group])
                ordered_runs[group] = merged
            entry["runs"] = ordered_runs
            out_variants.append(entry)

        output = {
            "schema": RUNS_SCHEMA,
            "runner": {
                "name": "eval/p1-display/run.py",
                "version": RUNNER_VERSION,
                "started_at": started_at,
                "dry_run": bool(args.dry_run),
                "base_url": args.base_url,
                "thinking_mode": thinking_mode,
                "thinking_param": plan[0]["payload"].get("thinking") if plan else None,
                "key_source": key_source,
                "prompt_construction": {
                    "source": "eval/p1-display/fixtures/p1-display-fixture.json",
                    "format": "material + 空行 + 问题 + <题号 题面> + 空行 + 固定输出格式说明",
                },
            },
            "fixture": {"path": display_path(fixture_path), "sha256": fixture_sha},
            "date": data.get("date"),
            "model": model,
            "temperature": temperature,
            "max_tokens": max_tokens,
            "thinking": thinking_mode,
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
              + ("（dry-run 请求计划，不能直接当成模型答案；可交给 score.py 做材料检查）" if args.dry_run else ""))
        if args.dry_run:
            return 0
        return 0 if failed == 0 else 1
    except KeyMissing as exc:
        print(f"[skip] {exc}；真实模型 P1 复验未运行（不联网、不写结果文件）。", file=sys.stderr)
        return 3
    except (RunError, SampleError, OSError, json.JSONDecodeError) as exc:
        print(f"错误：{exc}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
