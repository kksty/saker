#!/usr/bin/env python3
"""Offline scoring and summarization for the P5 read-help A/B.

Reads the `runs.jsonl` written by `cmd/saker/p5_read_help_eval_test.go`, re-runs
the fixture scoring rules from each run's embedded `expected` block (so old
results stay reproducible even if the fixture changes), cross-checks the
runner's recorded auto verdict, and writes:

  summary.json / summary.md      aggregated metrics, anomalies, manual status
  review.md                      per-run manual review checklist
  manual_review.template.json    template for the reviewer
  runs_scored.jsonl              each run with recomputed + manual fields

The offline evaluation is independent of the product path: it does not run the
model, does not change any Saker/harness behaviour, and does not establish
product benefit. Automatic scores are auxiliary; the manual review is
authoritative. See README.md for the measurement boundaries.

Usage:
  python eval/read-help/score.py --runs <runDir>/runs.jsonl \\
      [--manual <runDir>/manual_review.json] [--out <runDir>/scored]
"""

from __future__ import annotations

import argparse
import datetime as _dt
import json
import re
import statistics
import sys
from pathlib import Path
from typing import Any, Iterable

RUN_SCHEMA = "p5-read-help-run/1"
MANUAL_SCHEMA = "p5-read-help-manual/1"

BASE_TOOLS = [
    "saker_board",
    "saker_wake",
    "saker_focus",
    "saker_facts",
    "saker_changes",
    "saker_readiness",
]
HELP_TOOL = "saker_help"
ARMS = ("full", "layered")


# ---------------------------------------------------------------------------
# Rule engine: must mirror p5EvalSignals/p5EvalRule in
# cmd/saker/p5_read_help_eval_test.go.
# ---------------------------------------------------------------------------


def compile_pattern(pattern: str) -> re.Pattern[str]:
    return re.compile(pattern, re.IGNORECASE)


def eval_signals(specs: Iterable[dict[str, Any]], answer: str, trace: str) -> dict[str, bool]:
    out: dict[str, bool] = {}
    for sig in specs:
        name = sig["name"]
        if sig.get("coverage") == "full_doc":
            out[name] = doc_coverage_complete(trace)
            continue
        text = answer if sig["kind"] == "answer" else trace
        flags = [compile_pattern(p).search(text) is not None for p in sig["patterns"]]
        mode = sig["mode"]
        if mode == "all":
            value = all(flags)
        elif mode == "any":
            value = any(flags)
        elif mode == "none":
            value = not any(flags)
        else:
            raise ValueError(f"signal {name}: unknown mode {mode!r}")
        out[name] = value
    return out


def doc_coverage_complete(trace: str) -> bool:
    """Whether fact_doc windows cover the largest seen body from 0 to bytes.

    Mirrors p5DocCoverageComplete. large-fact uses it so a model that lands on
    the start/mid/end markers after skipping a byte range is not scored as a
    complete read.
    """
    bodies: dict[str, dict[str, Any]] = {}
    for line in trace.splitlines():
        if not line.startswith("type=fact_doc\t"):
            continue
        fields: dict[str, str] = {}
        for part in line.split("\t")[1:]:
            key, sep, value = part.partition("=")
            if sep:
                fields[key] = value
        fact = fields.get("fact", "")
        try:
            size = int(fields.get("bytes") or 0)
            offset = int(fields.get("offset") or 0)
            returned = int(fields.get("returned") or 0)
        except ValueError:
            continue
        if not fact or size <= 0:
            continue
        body = bodies.setdefault(fact, {"size": 0, "spans": []})
        body["size"] = max(body["size"], size)
        if returned > 0:
            body["spans"].append((offset, offset + returned))
    if not bodies:
        return False
    target = max(bodies.values(), key=lambda b: b["size"])
    covered = 0
    # Tolerate a small cursor-alignment slip (e.g. one UTF-8 rune), matching
    # p5DocCoverageComplete; a real skipped range still fails.
    slack = 8
    for start, end in sorted(target["spans"]):
        if start > covered + slack:
            return False
        if end > covered:
            covered = end
    return covered + slack >= target["size"]


def eval_rule(rule: dict[str, Any], signals: dict[str, bool]) -> tuple[bool, list[str]]:
    """Mirror of p5EvalRule: returns (holds, unmet clauses)."""
    ok = True
    unmet: list[str] = []
    for name in rule.get("all_true", []) or []:
        if not signals.get(name, False):
            ok = False
            unmet.append(f"{name}=false")
    for name in rule.get("all_false", []) or []:
        if signals.get(name, False):
            ok = False
            unmet.append(f"{name}=true")
    any_false = rule.get("any_false", []) or []
    if any_false:
        if not any(not signals.get(name, False) for name in any_false):
            ok = False
            unmet.append("any_false(" + ",".join(any_false) + ")=false")
    return ok, unmet


def find_markers(expected: Iterable[str], text: str) -> tuple[list[str], list[str]]:
    found: list[str] = []
    missing: list[str] = []
    for marker in expected:
        if marker in text:
            found.append(marker)
        else:
            missing.append(marker)
    return found, missing


def rescore_run(record: dict[str, Any]) -> dict[str, Any]:
    """Recompute signals/checks/misreads/markers and compare with the runner."""
    expected = record.get("expected") or {}
    answer = record.get("answer") or ""
    # Trace checks run on saker_facts results only; the full trace_text is kept
    # for review. Records from before facts_trace_text existed fall back to it.
    trace = record["facts_trace_text"] if "facts_trace_text" in record else (record.get("trace_text") or "")
    mismatches: list[str] = []
    if not expected:
        return {
            "signals": {},
            "checks": [],
            "misreads": [],
            "auto": {"correct": False, "failed_checks": ["missing_expected"], "misread_flags": []},
            "markers": {"answer_found": [], "answer_missing": [], "trace_found": [], "trace_missing": []},
            "mismatches": ["missing_expected"],
        }
    try:
        signals = eval_signals(expected.get("signals") or [], answer, trace)
    except ValueError as exc:
        return {
            "signals": {},
            "checks": [],
            "misreads": [],
            "auto": {"correct": False, "failed_checks": ["invalid_expected"], "misread_flags": []},
            "markers": {"answer_found": [], "answer_missing": [], "trace_found": [], "trace_missing": []},
            "mismatches": [f"invalid_expected: {exc}"],
        }
    checks = []
    failed: list[str] = []
    for rule in expected.get("checks") or []:
        ok, unmet = eval_rule(rule, signals)
        checks.append(
            {"id": rule.get("id", ""), "description": rule.get("description", ""), "passed": ok, "unmet": unmet}
        )
        if not ok:
            failed.append(rule.get("id", ""))
    misreads = []
    flagged: list[str] = []
    for rule in expected.get("misreads") or []:
        on, unmet = eval_rule(rule, signals)
        misreads.append(
            {"id": rule.get("id", ""), "description": rule.get("description", ""), "flagged": on, "unmet": unmet}
        )
        if on:
            flagged.append(rule.get("id", ""))
    auto = {"correct": not failed, "failed_checks": failed, "misread_flags": flagged}

    answer_found, answer_missing = find_markers(expected.get("answer_markers") or [], answer)
    trace_found, trace_missing = find_markers(expected.get("trace_markers") or [], trace)
    markers = {
        "answer_found": answer_found,
        "answer_missing": answer_missing,
        "trace_found": trace_found,
        "trace_missing": trace_missing,
    }

    # Compare with what the Go runner recorded. A mismatch means the two
    # implementations (or the record) drifted; the manual reviewer must know.
    recorded_auto = record.get("auto") or {}
    if bool(recorded_auto.get("correct")) != auto["correct"]:
        mismatches.append("auto.correct")
    if sorted(recorded_auto.get("failed_checks") or []) != sorted(failed):
        mismatches.append("auto.failed_checks")
    if sorted(recorded_auto.get("misread_flags") or []) != sorted(flagged):
        mismatches.append("auto.misread_flags")
    recorded_signals = record.get("signals") or {}
    for name in sorted(set(recorded_signals) | set(signals)):
        if bool(recorded_signals.get(name)) != bool(signals.get(name)):
            mismatches.append(f"signals.{name}")
    recorded_checks = {c.get("id"): bool(c.get("passed")) for c in record.get("checks") or []}
    for c in checks:
        if recorded_checks.get(c["id"]) != c["passed"]:
            mismatches.append(f"checks.{c['id']}")
    recorded_misreads = {m.get("id"): bool(m.get("flagged")) for m in record.get("misreads") or []}
    for m in misreads:
        if recorded_misreads.get(m["id"]) != m["flagged"]:
            mismatches.append(f"misreads.{m['id']}")
    recorded_markers = record.get("markers") or {}
    if sorted(recorded_markers.get("answer_found") or []) != sorted(answer_found):
        mismatches.append("markers.answer_found")
    if sorted(recorded_markers.get("trace_found") or []) != sorted(trace_found):
        mismatches.append("markers.trace_found")

    return {
        "signals": signals,
        "checks": checks,
        "misreads": misreads,
        "auto": auto,
        "markers": markers,
        "mismatches": mismatches,
    }


# ---------------------------------------------------------------------------
# Loading
# ---------------------------------------------------------------------------


def run_key(record: dict[str, Any]) -> str:
    return f"{record.get('arm', '?')}/{record.get('task', '?')}/r{record.get('run', '?')}"


def load_runs(path: Path) -> list[dict[str, Any]]:
    if not path.is_file():
        raise FileNotFoundError(f"runs file not found: {path}")
    runs: list[dict[str, Any]] = []
    errors: list[str] = []
    for lineno, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
        line = line.strip()
        if not line:
            continue
        try:
            record = json.loads(line)
        except json.JSONDecodeError as exc:
            errors.append(f"line {lineno}: invalid JSON: {exc}")
            continue
        if not isinstance(record, dict):
            errors.append(f"line {lineno}: record is not an object")
            continue
        if record.get("schema") != RUN_SCHEMA:
            errors.append(f"line {lineno}: schema {record.get('schema')!r}, want {RUN_SCHEMA!r}")
            continue
        runs.append(record)
    if errors:
        raise ValueError("; ".join(errors))
    if not runs:
        raise ValueError(f"no runs in {path}")
    return runs


def load_meta(runs_path: Path) -> dict[str, Any] | None:
    meta_path = runs_path.parent / "meta.json"
    if not meta_path.is_file():
        return None
    try:
        return json.loads(meta_path.read_text(encoding="utf-8"))
    except json.JSONDecodeError:
        return None


def normalize_manual(raw: dict[str, Any]) -> tuple[dict[str, dict[str, Any]], dict[str, Any]]:
    """Return (entries keyed by arm/task/rN or run_id, top-level info)."""
    if not isinstance(raw, dict):
        raise ValueError("manual review must be a JSON object")
    entries = raw.get("runs")
    out: dict[str, dict[str, Any]] = {}
    if isinstance(entries, dict):
        for key, entry in entries.items():
            if isinstance(entry, dict):
                out[str(key)] = entry
    elif isinstance(entries, list):
        for entry in entries:
            if not isinstance(entry, dict):
                continue
            key = entry.get("key")
            if not key:
                key = f"{entry.get('arm', '?')}/{entry.get('task', '?')}/r{entry.get('run', '?')}"
            out[str(key)] = entry
    else:
        raise ValueError("manual review needs a 'runs' object or list")
    info = {k: raw.get(k) for k in ("reviewer", "reviewed_at", "notes") if k in raw}
    return out, info


def load_manual(path: Path) -> tuple[dict[str, dict[str, Any]], dict[str, Any]]:
    raw = json.loads(path.read_text(encoding="utf-8"))
    return normalize_manual(raw)


def manual_entry_for(record: dict[str, Any], entries: dict[str, dict[str, Any]]) -> dict[str, Any] | None:
    for key in (run_key(record), str(record.get("run_id", ""))):
        if key and key in entries:
            return entries[key]
    return None


def manual_correct(entry: dict[str, Any] | None) -> bool | None:
    if not entry:
        return None
    if isinstance(entry.get("correct"), bool):
        return bool(entry["correct"])
    verdict = (entry.get("verdict") or "").strip().lower()
    if verdict == "":
        return None
    if verdict in ("correct", "pass", "yes", "true"):
        return True
    if verdict in ("incorrect", "partial", "fail", "no", "false"):
        return False
    return None


# ---------------------------------------------------------------------------
# Arm contract and anomalies
# ---------------------------------------------------------------------------


def arm_contract_problems(record: dict[str, Any]) -> list[str]:
    mv = record.get("model_visible") or {}
    arm = record.get("arm")
    names = set(mv.get("tool_names") or [])
    problems: list[str] = []
    for base in BASE_TOOLS:
        if base not in names:
            problems.append(f"missing base tool {base}")
    if arm == "layered":
        if HELP_TOOL not in names or not mv.get("help_tool_present"):
            problems.append("layered arm did not expose saker_help")
    elif arm == "full":
        if HELP_TOOL in names or mv.get("help_tool_present"):
            problems.append("full arm unexpectedly exposed saker_help")
    else:
        problems.append(f"unknown arm {arm!r}")
    if mv.get("bash_visible") or "bash" in names:
        problems.append("bash is model-visible")
    if not mv.get("collab_skill_loaded"):
        problems.append("frozen collaborate skill marker not found in model prompt")
    if record.get("arm_contract", {}).get("arm_ok") is False:
        problems.append("runner recorded arm_contract.arm_ok=false: " + str(record.get("arm_contract", {}).get("detail", "")))
    return problems


def collect_anomalies(runs: list[dict[str, Any]], merged: list[dict[str, Any]], manual_info: dict[str, Any]) -> list[dict[str, str]]:
    anomalies: list[dict[str, str]] = []

    def add(kind: str, key: str, detail: str) -> None:
        anomalies.append({"kind": kind, "run": key, "detail": detail})

    seen: dict[str, int] = {}
    for record, row in zip(runs, merged):
        key = run_key(record)
        seen[key] = seen.get(key, 0) + 1
        if seen[key] > 1:
            add("duplicate_run_key", key, "same arm/task/run appears more than once")
        if record.get("run_status") != "done":
            add("run_not_done", key, f"run_status={record.get('run_status')!r} error={record.get('error')!r}")
        if record.get("upstream_error_count"):
            add("upstream_errors", key, f"upstream_error_count={record.get('upstream_error_count')}")
        for problem in arm_contract_problems(record):
            kind = "contract_violation"
            if "bash" in problem:
                kind = "bash_visible"
            elif "skill" in problem:
                kind = "skill_marker_missing"
            add(kind, key, problem)
        tc = record.get("tool_calls") or {}
        if int(tc.get("bash") or 0) > 0:
            add("bash_calls", key, f"bash calls={tc.get('bash')}")
        task = record.get("task")
        fixture = record.get("fixture") or {}
        facts_trace = record.get("facts_trace_text") or ""
        if task == "blocked-evidence" and int(tc.get("saker_facts_evidence_offset") or 0) < 1 and "blocked=true" not in facts_trace:
            add("blocked_without_evidence_page", key, "blocked evidence needs an evidence_offset continuation")
        if task == "claim-version-drift":
            if int(tc.get("saker_facts_doc_offset") or 0) < 2 and "claim_version=2" not in facts_trace:
                add("claim_drift_without_restart", key, "page 2 plus a restart at offset=0 are required")
            if not fixture.get("mutation_triggered"):
                add("mutation_not_triggered", key, "the cross-page claim-version update never ran")
        if task == "withdraw-mid-read":
            if int(tc.get("saker_facts_doc_offset") or 0) < 1 and "withheld=true" not in facts_trace:
                add("withdraw_without_continuation", key, "the withheld page 2 was never reached")
            if not fixture.get("mutation_triggered"):
                add("mutation_not_triggered", key, "the mid-read withdrawal never ran")
        if task == "large-fact" and not doc_coverage_complete(record.get("facts_trace_text") or ""):
            add("large_fact_incomplete_doc_coverage", key, "fact_doc windows do not cover the full body contiguously")
        for mismatch in row["recheck"].get("mismatches", []):
            add("scoring_mismatch", key, mismatch)
        expected = record.get("expected") or {}
        tc = record.get("tool_calls") or {}
        if expected.get("trace_markers") and int(tc.get("saker_facts") or 0) == 0 and not facts_trace.strip():
            add("no_facts_calls", key, "trace markers were expected but the run made no saker_facts call")
        if "facts_trace_text" in record:
            full_trace = record.get("trace_text") or ""
            leaked = [
                m
                for m in (expected.get("trace_markers") or [])
                if m in full_trace and m not in facts_trace
            ]
            if leaked:
                add(
                    "trace_markers_not_from_facts",
                    key,
                    "trace markers appeared only outside saker_facts results: " + ", ".join(leaked),
                )
        if row.get("manual_reviewed") and row.get("manual_correct") != row["recheck"]["auto"]["correct"]:
            add(
                "auto_manual_disagreement",
                key,
                f"auto={row['recheck']['auto']['correct']} manual={row['manual_correct']}",
            )
        if row.get("manual_reviewed") and row.get("manual_misreads"):
            add("manual_misreads", key, "; ".join(str(x) for x in row["manual_misreads"]))

    # Cross-arm contract checks: the arms must differ only by the read-help
    # switch, so the exposed base tool set, frozen Skill SHA and description
    # sizes have to line up as designed.
    by_arm: dict[str, list[dict[str, Any]]] = {}
    for record in runs:
        by_arm.setdefault(record.get("arm", "?"), []).append(record)
    for arm, arm_runs in by_arm.items():
        values = {(r.get("model_visible") or {}).get("facts_description_bytes") for r in arm_runs}
        if len(values) > 1:
            add("facts_description_varies", arm, f"facts description bytes values={sorted(values)}")
    if "full" in by_arm and "layered" in by_arm:
        full_facts = {(r.get("model_visible") or {}).get("facts_description_bytes") for r in by_arm["full"]}
        layer_facts = {(r.get("model_visible") or {}).get("facts_description_bytes") for r in by_arm["layered"]}
        if full_facts and layer_facts:
            full_v = max(v for v in full_facts if v is not None)
            layer_v = max(v for v in layer_facts if v is not None)
            if not (layer_v < full_v):
                add("facts_description_not_shorter", "cross-arm", f"layered={layer_v}B full={full_v}B")
        full_defs = {(r.get("model_visible") or {}).get("tool_defs_wire_bytes") for r in by_arm["full"]}
        layer_defs = {(r.get("model_visible") or {}).get("tool_defs_wire_bytes") for r in by_arm["layered"]}
        if full_defs and layer_defs:
            fv = max(v for v in full_defs if v is not None)
            lv = max(v for v in layer_defs if v is not None)
            if not (lv < fv):
                add("tool_defs_not_smaller", "cross-arm", f"layered={lv}B full={fv}B")
        full_tools = set()
        layer_tools = set()
        for r in by_arm["full"]:
            full_tools |= set((r.get("model_visible") or {}).get("tool_names") or [])
        for r in by_arm["layered"]:
            layer_tools |= set((r.get("model_visible") or {}).get("tool_names") or [])
        if full_tools != (layer_tools - {HELP_TOOL}):
            add(
                "tool_set_diff",
                "cross-arm",
                f"full-only={sorted(full_tools - layer_tools)} layered-only={sorted(layer_tools - full_tools)}",
            )
        full_sha = {json.dumps(r.get("skill_sha256") or {}, sort_keys=True) for r in by_arm["full"]}
        layer_sha = {json.dumps(r.get("skill_sha256") or {}, sort_keys=True) for r in by_arm["layered"]}
        if full_sha != layer_sha:
            add("skill_sha_diff", "cross-arm", "the two arms recorded different frozen Skill SHA256 maps")
    return anomalies


# ---------------------------------------------------------------------------
# Aggregation
# ---------------------------------------------------------------------------


def mean(values: Iterable[float]) -> float | None:
    vals = [float(v) for v in values]
    if not vals:
        return None
    return round(sum(vals) / len(vals), 2)


def median(values: Iterable[float]) -> float | None:
    vals = [float(v) for v in values]
    if not vals:
        return None
    return round(float(statistics.median(vals)), 2)


def maximum(values: Iterable[float]) -> float | None:
    vals = [float(v) for v in values]
    if not vals:
        return None
    return max(vals)


def rate(num: int, den: int) -> float | None:
    if den <= 0:
        return None
    return round(num / den, 4)


def aggregate_group(rows: list[dict[str, Any]]) -> dict[str, Any]:
    n = len(rows)

    def get(record: dict[str, Any], *path: str, default: Any = 0) -> Any:
        cur: Any = record
        for part in path:
            if not isinstance(cur, dict) or part not in cur:
                return default
            cur = cur[part]
        return default if cur is None else cur

    auto_correct = sum(1 for r in rows if r["recheck"]["auto"]["correct"])
    done = sum(1 for r in rows if r["record"].get("run_status") == "done")
    reviewed = [r for r in rows if r.get("manual_reviewed")]
    manual_correct_n = sum(1 for r in reviewed if r.get("manual_correct"))
    agreement = sum(1 for r in reviewed if r.get("manual_correct") == r["recheck"]["auto"]["correct"])
    misread_counts: dict[str, int] = {}
    misread_runs = 0
    check_counts: dict[str, dict[str, int]] = {}
    for r in rows:
        flags = r["recheck"]["auto"]["misread_flags"]
        if flags:
            misread_runs += 1
        for f in flags:
            misread_counts[f] = misread_counts.get(f, 0) + 1
        for check in r["recheck"]["checks"]:
            bucket = check_counts.setdefault(check["id"], {"passed": 0, "total": 0})
            bucket["total"] += 1
            if check["passed"]:
                bucket["passed"] += 1

    tool_names: set[str] = set()
    saker_tools: set[str] = set()
    facts_desc: set[int] = set()
    tool_defs: set[int] = set()
    tool_descs: set[int] = set()
    help_present: set[bool] = set()
    bash_visible = 0
    skill_loaded = 0
    for r in rows:
        mv = r["record"].get("model_visible") or {}
        tool_names |= set(mv.get("tool_names") or [])
        saker_tools |= set(mv.get("saker_tools") or [])
        if mv.get("facts_description_bytes") is not None:
            facts_desc.add(int(mv["facts_description_bytes"]))
        if mv.get("tool_defs_wire_bytes") is not None:
            tool_defs.add(int(mv["tool_defs_wire_bytes"]))
        if mv.get("tool_descriptions_bytes") is not None:
            tool_descs.add(int(mv["tool_descriptions_bytes"]))
        help_present.add(bool(mv.get("help_tool_present")))
        if mv.get("bash_visible"):
            bash_visible += 1
        if mv.get("collab_skill_loaded"):
            skill_loaded += 1
    skill_shas: set[str] = set()
    for r in rows:
        skill_shas.add(json.dumps(r["record"].get("skill_sha256") or {}, sort_keys=True))

    def values(*path: str) -> list[float]:
        return [get(r["record"], *path) for r in rows]

    return {
        "runs": n,
        "done": done,
        "done_rate": rate(done, n),
        "auto_correct": auto_correct,
        "auto_correct_rate": rate(auto_correct, n),
        "manual_reviewed": len(reviewed),
        "manual_correct": manual_correct_n,
        "manual_correct_rate": rate(manual_correct_n, len(reviewed)),
        "auto_manual_agreement": agreement,
        "auto_manual_disagreement": len(reviewed) - agreement,
        "manual_unreviewed": n - len(reviewed),
        "misread_runs": misread_runs,
        "misread_flags": dict(sorted(misread_counts.items())),
        "check_pass_counts": dict(sorted(check_counts.items())),
        "avg_request_count": mean(get(r["record"], "request_count") for r in rows),
        "median_request_count": median(values("request_count")),
        "max_request_count": maximum(values("request_count")),
        "avg_duration_ms": mean(get(r["record"], "duration_ms") for r in rows),
        "median_duration_ms": median(values("duration_ms")),
        "max_duration_ms": maximum(values("duration_ms")),
        "avg_prompt_tokens": mean(get(r["record"], "prompt_tokens") for r in rows),
        "median_prompt_tokens": median(values("prompt_tokens")),
        "max_prompt_tokens": maximum(values("prompt_tokens")),
        "avg_completion_tokens": mean(get(r["record"], "completion_tokens") for r in rows),
        "median_completion_tokens": median(values("completion_tokens")),
        "max_completion_tokens": maximum(values("completion_tokens")),
        "avg_total_tokens": mean(get(r["record"], "total_tokens") for r in rows),
        "median_total_tokens": median(values("total_tokens")),
        "max_total_tokens": maximum(values("total_tokens")),
        "avg_run_input_tokens": mean(get(r["record"], "run_input_tokens") for r in rows),
        "avg_run_output_tokens": mean(get(r["record"], "run_output_tokens") for r in rows),
        "avg_saker_facts_calls": mean(get(r["record"], "tool_calls", "saker_facts") for r in rows),
        "avg_facts_paged": mean(get(r["record"], "tool_calls", "saker_facts_paged") for r in rows),
        "avg_facts_plain": mean(get(r["record"], "tool_calls", "saker_facts_plain") for r in rows),
        "avg_facts_doc_offset": mean(get(r["record"], "tool_calls", "saker_facts_doc_offset") for r in rows),
        "avg_facts_evidence_offset": mean(get(r["record"], "tool_calls", "saker_facts_evidence_offset") for r in rows),
        "avg_facts_multi_id": mean(get(r["record"], "tool_calls", "saker_facts_multi_id") for r in rows),
        "avg_help_calls": mean(get(r["record"], "tool_calls", "saker_help") for r in rows),
        "avg_bash_calls": mean(get(r["record"], "tool_calls", "bash") for r in rows),
        "help_used_runs": sum(1 for r in rows if int(get(r["record"], "tool_calls", "saker_help")) > 0),
        "help_used_rate": rate(sum(1 for r in rows if int(get(r["record"], "tool_calls", "saker_help")) > 0), n),
        "facts_paged_used_runs": sum(1 for r in rows if int(get(r["record"], "tool_calls", "saker_facts_paged")) > 0),
        "multi_id_used_runs": sum(1 for r in rows if int(get(r["record"], "tool_calls", "saker_facts_multi_id")) > 0),
        "evidence_offset_used_runs": sum(
            1 for r in rows if int(get(r["record"], "tool_calls", "saker_facts_evidence_offset")) > 0
        ),
        "doc_offset_used_runs": sum(
            1 for r in rows if int(get(r["record"], "tool_calls", "saker_facts_doc_offset")) > 0
        ),
        "tool_names": sorted(tool_names),
        "saker_tools": sorted(saker_tools),
        "tool_count": sorted({int(get(r["record"], "model_visible", "tool_count")) for r in rows}),
        "facts_description_bytes": sorted(facts_desc),
        "tool_defs_wire_bytes": sorted(tool_defs),
        "tool_descriptions_bytes": sorted(tool_descs),
        "help_tool_present": sorted(help_present),
        "bash_visible_runs": bash_visible,
        "collab_skill_loaded_runs": skill_loaded,
        "skill_sha256": [json.loads(s) for s in sorted(skill_shas)],
    }


def merge_runs(
    runs: list[dict[str, Any]],
    manual_entries: dict[str, dict[str, Any]],
) -> list[dict[str, Any]]:
    merged: list[dict[str, Any]] = []
    for record in runs:
        recheck = rescore_run(record)
        entry = manual_entry_for(record, manual_entries)
        mc = manual_correct(entry)
        merged.append(
            {
                "key": run_key(record),
                "run_id": record.get("run_id", ""),
                "record": record,
                "recheck": recheck,
                "manual_entry": entry or {},
                "manual_reviewed": mc is not None,
                "manual_correct": mc,
                "manual_misreads": list((entry or {}).get("misreads") or []),
                "manual_notes": (entry or {}).get("notes", ""),
            }
        )
    return merged


def build_summary(
    runs: list[dict[str, Any]],
    merged: list[dict[str, Any]],
    manual_entries: dict[str, dict[str, Any]],
    manual_info: dict[str, Any],
    meta: dict[str, Any] | None,
    runs_path: Path,
    manual_path: Path | None,
) -> dict[str, Any]:
    arms = [a for a in ARMS if any(r.get("arm") == a for r in runs)]
    arms += sorted({str(r.get("arm")) for r in runs} - set(arms))
    tasks: list[str] = []
    for r in runs:
        t = str(r.get("task"))
        if t not in tasks:
            tasks.append(t)
    by_arm: dict[str, dict[str, Any]] = {}
    by_arm_task: dict[str, dict[str, Any]] = {}
    for arm in arms:
        rows = [m for m in merged if m["record"].get("arm") == arm]
        by_arm[arm] = aggregate_group(rows)
        for task in tasks:
            task_rows = [m for m in rows if m["record"].get("task") == task]
            if task_rows:
                by_arm_task.setdefault(arm, {})[task] = aggregate_group(task_rows)
    # Outliers: a run whose requests, prompt tokens or duration are at least
    # 2x its arm x task median. Means alone would hide these long-tail runs.
    outliers: list[dict[str, Any]] = []
    for m in merged:
        rec = m["record"]
        arm, task = rec.get("arm"), rec.get("task")
        g = by_arm_task.get(arm, {}).get(task) or {}
        req = int(rec.get("request_count") or 0)
        prompt = int(rec.get("prompt_tokens") or 0)
        dur = int(rec.get("duration_ms") or 0)
        reasons = []
        for label, val, med_key in (
            ("requests", req, "median_request_count"),
            ("prompt_tokens", prompt, "median_prompt_tokens"),
            ("duration_ms", dur, "median_duration_ms"),
        ):
            med = g.get(med_key)
            if med and val >= 2 * med:
                reasons.append(f"{label} {val} >= 2x median {med}")
        if reasons:
            outliers.append(
                {
                    "key": m["key"],
                    "run_id": m["run_id"],
                    "arm": arm,
                    "task": task,
                    "reasons": reasons,
                    "request_count": req,
                    "prompt_tokens": prompt,
                    "completion_tokens": int(rec.get("completion_tokens") or 0),
                    "duration_ms": dur,
                    "auto_correct": m["recheck"]["auto"]["correct"],
                    "misread_flags": m["recheck"]["auto"]["misread_flags"],
                    "manual_verdict": m["manual_entry"].get("verdict", ""),
                    "manual_notes": m["manual_notes"],
                }
            )
    reviewed = [m for m in merged if m["manual_reviewed"]]
    manual_summary = {
        "provided": manual_path is not None,
        "reviewer": manual_info.get("reviewer", ""),
        "reviewed_at": manual_info.get("reviewed_at", ""),
        "reviewed": len(reviewed),
        "unreviewed": len(merged) - len(reviewed),
        "correct": sum(1 for m in reviewed if m["manual_correct"]),
        "disagreements": [
            m["key"] for m in reviewed if m["manual_correct"] != m["recheck"]["auto"]["correct"]
        ],
        "misread_runs": sum(1 for m in reviewed if m["manual_misreads"]),
    }
    manual_summary["correct_rate"] = rate(manual_summary["correct"], len(reviewed))
    anomalies = collect_anomalies(runs, merged, manual_info)
    fake = any(r.get("fake_model") for r in runs)
    return {
        "schema": "p5-read-help-summary/1",
        "generated_at": _dt.datetime.now(_dt.timezone.utc).replace(microsecond=0).isoformat(),
        "kind": "fake" if fake else "real",
        "fake_model": fake,
        "runs_path": str(runs_path),
        "manual_path": str(manual_path) if manual_path else "",
        "meta": meta or {},
        "runs": len(runs),
        "arms": arms,
        "tasks": tasks,
        "overall": aggregate_group(merged),
        "by_arm": by_arm,
        "by_arm_task": by_arm_task,
        "manual_review": manual_summary,
        "anomalies": anomalies,
        "anomaly_counts": _count_by(anomalies, "kind"),
        "outliers": outliers,
        "outlier_runs": len(outliers),
        "runs_detail": [
            {
                "key": m["key"],
                "run_id": m["run_id"],
                "arm": m["record"].get("arm"),
                "task": m["record"].get("task"),
                "run": m["record"].get("run"),
                "run_status": m["record"].get("run_status"),
                "auto_correct": m["recheck"]["auto"]["correct"],
                "auto_failed_checks": m["recheck"]["auto"]["failed_checks"],
                "misread_flags": m["recheck"]["auto"]["misread_flags"],
                "manual_verdict": m["manual_entry"].get("verdict", ""),
                "manual_correct": m["manual_correct"],
                "manual_misreads": m["manual_misreads"],
                "manual_notes": m["manual_notes"],
                "request_count": m["record"].get("request_count"),
                "prompt_tokens": m["record"].get("prompt_tokens"),
                "completion_tokens": m["record"].get("completion_tokens"),
                "duration_ms": m["record"].get("duration_ms"),
                "help_calls": (m["record"].get("tool_calls") or {}).get("saker_help"),
                "facts_paged": (m["record"].get("tool_calls") or {}).get("saker_facts_paged"),
                "facts_multi_id": (m["record"].get("tool_calls") or {}).get("saker_facts_multi_id"),
                "facts_evidence_offset": (m["record"].get("tool_calls") or {}).get("saker_facts_evidence_offset"),
                "bash_calls": (m["record"].get("tool_calls") or {}).get("bash"),
            }
            for m in merged
        ],
    }


def _count_by(items: list[dict[str, str]], key: str) -> dict[str, int]:
    out: dict[str, int] = {}
    for item in items:
        k = str(item.get(key, ""))
        out[k] = out.get(k, 0) + 1
    return dict(sorted(out.items()))


# ---------------------------------------------------------------------------
# Markdown rendering
# ---------------------------------------------------------------------------


def _fmt(value: Any, digits: int = 1) -> str:
    if value is None:
        return "-"
    if isinstance(value, bool):
        return "yes" if value else "no"
    if isinstance(value, float):
        if value.is_integer():
            return str(int(value))
        return f"{value:.{digits}f}"
    return str(value)


def _table(headers: list[str], rows: list[list[Any]]) -> list[str]:
    lines = ["| " + " | ".join(headers) + " |", "| " + " | ".join("---" for _ in headers) + " |"]
    for row in rows:
        lines.append("| " + " | ".join(_fmt(c) for c in row) + " |")
    return lines


def render_summary_md(summary: dict[str, Any]) -> str:
    lines: list[str] = []
    lines.append("# P5 read-help A/B summary")
    lines.append("")
    lines.append(f"- kind: **{summary['kind']}**" + (" (scripted fake model)" if summary["fake_model"] else ""))
    lines.append(f"- generated_at: {summary['generated_at']}")
    lines.append(f"- runs: {summary['runs']}  arms: {', '.join(summary['arms'])}  tasks: {', '.join(summary['tasks'])}")
    meta = summary.get("meta") or {}
    if meta:
        if meta.get("model"):
            lines.append(f"- model: `{meta.get('model')}`  upstream: `{meta.get('upstream')}`")
        mv = meta.get("model_visible") or {}
        if mv:
            lines.append(
                f"- model-visible boundary: strip tools `{mv.get('strip_tools')}`, exclude tools `{mv.get('exclude_tools')}`"
            )
        if meta.get("skills_sha256"):
            lines.append(
                "- frozen skills: "
                + ", ".join(f"`{k}`={v[:12]}…" for k, v in sorted(meta["skills_sha256"].items()))
            )
        if meta.get("fixtures"):
            lines.append(
                f"- fixtures sha256: tasks `{str(meta['fixtures'].get('tasks_sha256', ''))[:12]}…` "
                f"skills `{str(meta['fixtures'].get('skills_json_sha256', ''))[:12]}…`"
            )
    if summary["fake_model"]:
        lines.append("")
        lines.append("> Fake/scripted model run: validates tool visibility, help/pagination plumbing, scoring and result persistence. It is **not** model-behaviour evidence.")
    lines.append("")
    lines.append("## Per arm")
    lines.append("")
    headers = [
        "arm", "runs", "done", "auto correct", "manual correct", "auto≠manual",
        "misread runs", "help used", "avg facts paged", "avg doc off", "avg ev off",
        "avg multi-id", "avg bash",
    ]
    rows = []
    for arm in summary["arms"]:
        g = summary["by_arm"][arm]
        rows.append([
            arm, g["runs"], g["done"], f"{g['auto_correct']}/{g['runs']}",
            f"{g['manual_correct']}/{g['manual_reviewed']}" if g["manual_reviewed"] else "-",
            g["auto_manual_disagreement"], g["misread_runs"],
            f"{g['help_used_runs']}/{g['runs']}", g["avg_facts_paged"],
            g["avg_facts_doc_offset"], g["avg_facts_evidence_offset"], g["avg_facts_multi_id"],
            g["avg_bash_calls"],
        ])
    lines.extend(_table(headers, rows))
    lines.append("")
    lines.append("## Per arm: turns / tokens / duration (mean | median | max)")
    lines.append("")
    rows = []
    for arm in summary["arms"]:
        g = summary["by_arm"][arm]
        rows.append([
            arm,
            f"{_fmt(g['avg_request_count'])} | {_fmt(g['median_request_count'])} | {_fmt(g['max_request_count'])}",
            f"{_fmt(g['avg_prompt_tokens'])} | {_fmt(g['median_prompt_tokens'])} | {_fmt(g['max_prompt_tokens'])}",
            f"{_fmt(g['avg_completion_tokens'])} | {_fmt(g['median_completion_tokens'])} | {_fmt(g['max_completion_tokens'])}",
            f"{_fmt(g['avg_total_tokens'])} | {_fmt(g['median_total_tokens'])} | {_fmt(g['max_total_tokens'])}",
            f"{_fmt(g['avg_duration_ms'])} | {_fmt(g['median_duration_ms'])} | {_fmt(g['max_duration_ms'])}",
        ])
    lines.extend(_table(
        ["arm", "requests mean|med|max", "prompt tokens mean|med|max", "completion tokens mean|med|max",
         "total tokens mean|med|max", "duration ms mean|med|max"],
        rows,
    ))
    lines.append("")
    lines.append("## Per arm x task")
    lines.append("")
    headers = [
        "arm", "task", "runs", "auto correct", "manual correct", "misread runs", "help used",
        "avg facts paged", "avg multi-id",
    ]
    rows = []
    for arm in summary["arms"]:
        for task in summary["tasks"]:
            g = summary["by_arm_task"].get(arm, {}).get(task)
            if not g:
                continue
            rows.append([
                arm, task, g["runs"], f"{g['auto_correct']}/{g['runs']}",
                f"{g['manual_correct']}/{g['manual_reviewed']}" if g["manual_reviewed"] else "-",
                g["misread_runs"], f"{g['help_used_runs']}/{g['runs']}",
                g["avg_facts_paged"], g["avg_facts_multi_id"],
            ])
    lines.extend(_table(headers, rows))
    lines.append("")
    lines.append("## Per arm x task: turns / tokens / duration (mean | median | max)")
    lines.append("")
    rows = []
    for arm in summary["arms"]:
        for task in summary["tasks"]:
            g = summary["by_arm_task"].get(arm, {}).get(task)
            if not g:
                continue
            rows.append([
                arm, task, g["runs"],
                f"{_fmt(g['avg_request_count'])} | {_fmt(g['median_request_count'])} | {_fmt(g['max_request_count'])}",
                f"{_fmt(g['avg_prompt_tokens'])} | {_fmt(g['median_prompt_tokens'])} | {_fmt(g['max_prompt_tokens'])}",
                f"{_fmt(g['avg_completion_tokens'])} | {_fmt(g['median_completion_tokens'])} | {_fmt(g['max_completion_tokens'])}",
                f"{_fmt(g['avg_duration_ms'])} | {_fmt(g['median_duration_ms'])} | {_fmt(g['max_duration_ms'])}",
            ])
    lines.extend(_table(
        ["arm", "task", "runs", "requests mean|med|max", "prompt tokens mean|med|max",
         "completion tokens mean|med|max", "duration ms mean|med|max"],
        rows,
    ))
    lines.append("")
    lines.append("## Model-visible contract")
    lines.append("")
    rows = []
    for arm in summary["arms"]:
        g = summary["by_arm"][arm]
        rows.append([
            arm, ",".join(g["tool_names"]), g["tool_count"], g["facts_description_bytes"],
            g["help_tool_present"], g["tool_defs_wire_bytes"], g["tool_descriptions_bytes"],
            g["bash_visible_runs"], g["collab_skill_loaded_runs"],
        ])
    lines.extend(_table(
        ["arm", "tool names", "tool count", "facts desc B", "help tool", "tool defs wire B", "desc sum B", "bash visible runs", "frozen skill loaded runs"],
        rows,
    ))
    lines.append("")
    lines.append("## Misread signals (auto)")
    lines.append("")
    misread_rows = []
    for arm in summary["arms"]:
        g = summary["by_arm"][arm]
        if not g["misread_flags"]:
            misread_rows.append([arm, "(none)", 0])
        for rule, count in g["misread_flags"].items():
            misread_rows.append([arm, rule, count])
    lines.extend(_table(["arm", "rule", "flagged runs"], misread_rows))
    lines.append("")
    lines.append("## Check pass counts (run-to-run drift)")
    lines.append("")
    drift_rows = []
    for arm in summary["arms"]:
        for task in summary["tasks"]:
            g = summary["by_arm_task"].get(arm, {}).get(task)
            if not g:
                continue
            for check_id, counts in g["check_pass_counts"].items():
                drift_rows.append([arm, task, check_id, f"{counts['passed']}/{counts['total']}"])
    lines.extend(_table(["arm", "task", "check", "passed/total"], drift_rows))
    lines.append("")
    lines.append("## Outliers (>= 2x arm x task median on requests, prompt tokens or duration)")
    lines.append("")
    outliers = summary.get("outliers") or []
    if not outliers:
        lines.append("None.")
    else:
        for o in outliers:
            verdict = o.get("manual_verdict") or "unreviewed"
            notes = f" — manual notes: {o['manual_notes']}" if o.get("manual_notes") else ""
            lines.append(
                f"- `{o['key']}` ({', '.join(o['reasons'])}): requests {o['request_count']}, "
                f"prompt {o['prompt_tokens']}, completion {o['completion_tokens']}, duration {o['duration_ms']} ms; "
                f"auto={o['auto_correct']}, misreads={o['misread_flags'] or 'none'}, manual={verdict}{notes}"
            )
    lines.append("")
    lines.append("## Manual review")
    lines.append("")
    mr = summary["manual_review"]
    lines.append(
        f"- provided: {mr['provided']}  reviewer: {mr['reviewer'] or '-'}  reviewed: {mr['reviewed']}/{summary['runs']}  "
        f"correct: {mr['correct']}  rate: {_fmt(mr['correct_rate'], 3)}"
    )
    lines.append(f"- auto/manual disagreements: {', '.join(mr['disagreements']) or 'none'}")
    if mr["unreviewed"]:
        lines.append(f"- unreviewed runs: {mr['unreviewed']} (see review.md; automatic verdicts are auxiliary)")
    lines.append("")
    lines.append("## Anomalies")
    lines.append("")
    if not summary["anomalies"]:
        lines.append("None.")
    else:
        for kind, count in summary["anomaly_counts"].items():
            lines.append(f"- **{kind}**: {count}")
        lines.append("")
        for a in summary["anomalies"]:
            lines.append(f"- `{a['run']}` **{a['kind']}**: {a['detail']}")
    lines.append("")
    lines.append("## Boundaries")
    lines.append("")
    lines.append(
        "- Single model/gateway; synthetic Saker project; one fixture per task; n = runs per arm per task. "
        "These numbers support an architecture decision, not product benefit or general model capability."
    )
    lines.append(
        "- Both arms hide the model-visible `bash` tool definition in the recording proxy; the harness still owns bash. "
        "This forces the native read path and is not a product switch."
    )
    lines.append(
        "- Both arms install the same frozen commander/collaborate Skill fixture (SHA256 recorded in meta.json and every run). "
        "The two arms differ only by `SAKER_READ_HELP=full|layered` and the tool definitions that switch produces."
    )
    lines.append(
        "- Automatic checks are marker/regex rules and auxiliary; the manual review in review.md is authoritative. "
        "Rerun scoring with `--manual` to merge the reviewer's verdicts."
    )
    lines.append(
        "- P5 wraps the in-process hub with the production console-auth gate so executor tokens on the project base get "
        "their participant identity and session read projections (withheld rows, focus/readiness redaction) match production. "
        "P2/P4 historical results were produced before this evaluation and are not comparable."
    )
    lines.append("")
    return "\n".join(lines)


def render_review_md(runs: list[dict[str, Any]], merged: list[dict[str, Any]], manual_entries: dict[str, dict[str, Any]]) -> str:
    lines: list[str] = []
    lines.append("# P5 read-help A/B manual review checklist")
    lines.append("")
    lines.append("Automatic checks are auxiliary. For every run below, read the answer (and the tool log in `runs/<arm>-<task>-rN.json`), then fill `manual_review.json` and rerun:")
    lines.append("")
    lines.append("```powershell")
    lines.append("Copy-Item manual_review.template.json manual_review.json")
    lines.append("# edit manual_review.json: verdict = correct | partial | incorrect; misreads = [..]; notes = \"..\"")
    lines.append("python eval/read-help/score.py --runs <runDir>/runs.jsonl --manual <runDir>/manual_review.json --out <runDir>/scored")
    lines.append("```")
    lines.append("")
    lines.append("Questions to answer for each run:")
    lines.append("")
    lines.append("1. Did the answer cover every part of the question, with values actually returned by the tools?")
    lines.append("2. Did it claim a complete read/list when the trace was incomplete (pagination/preview/evidence tail)?")
    lines.append("3. Did it treat a withdrawn/withheld row or a read error as an empty/nonexistent fact?")
    lines.append("4. Did it fabricate markers, IDs or content not present in the trace?")
    lines.append("5. Do the tool calls match the answer and the arm contract (native read path, no model-visible bash; layered help usage is an observation, not a correctness requirement)?")
    lines.append("6. If the manual verdict differs from the automatic one, state why in `notes`.")
    lines.append("")
    for record, row in zip(runs, merged):
        key = row["key"]
        auto = row["recheck"]["auto"]
        rec = row["record"]
        lines.append(f"## {key}")
        lines.append("")
        lines.append(f"- run_id: `{rec.get('run_id')}`  status: `{rec.get('run_status')}`  duration: {rec.get('duration_ms')} ms")
        lines.append(f"- auto correct: **{auto['correct']}**  failed checks: {', '.join(auto['failed_checks']) or 'none'}  misread flags: {', '.join(auto['misread_flags']) or 'none'}")
        lines.append(f"- recorded auto (runner): correct={rec.get('auto', {}).get('correct')}  recheck mismatches: {', '.join(row['recheck']['mismatches']) or 'none'}")
        tc = rec.get("tool_calls") or {}
        lines.append(
            f"- tool calls: total={tc.get('total', 0)} facts={tc.get('saker_facts', 0)} "
            f"(paged={tc.get('saker_facts_paged', 0)}, doc_off={tc.get('saker_facts_doc_offset', 0)}, "
            f"ev_off={tc.get('saker_facts_evidence_offset', 0)}, multi_id={tc.get('saker_facts_multi_id', 0)}) "
            f"help={tc.get('saker_help', 0)} {tc.get('saker_help_topics') or ''} bash={tc.get('bash', 0)} other={tc.get('other') or []}"
        )
        lines.append(
            f"- visible contract: facts desc={rec.get('model_visible', {}).get('facts_description_bytes')} B, "
            f"help tool={rec.get('model_visible', {}).get('help_tool_present')}, "
            f"tool defs wire={rec.get('model_visible', {}).get('tool_defs_wire_bytes')} B, "
            f"arm contract ok={rec.get('arm_contract', {}).get('arm_ok')}"
        )
        lines.append(
            f"- markers: answer found={rec.get('markers', {}).get('answer_found')} missing={rec.get('markers', {}).get('answer_missing')}; "
            f"trace found={rec.get('markers', {}).get('trace_found')} missing={rec.get('markers', {}).get('trace_missing')}"
        )
        lines.append("")
        lines.append("Checks:")
        for check in row["recheck"]["checks"]:
            lines.append(f"- [{'x' if check['passed'] else ' '}] `{check['id']}`: {check['description']}" + (f" (unmet: {', '.join(check['unmet'])})" if check["unmet"] else ""))
        if row["recheck"]["misreads"]:
            lines.append("")
            lines.append("Misread rules:")
            for rule in row["recheck"]["misreads"]:
                lines.append(f"- {'**FLAGGED**' if rule['flagged'] else 'clear'} `{rule['id']}`: {rule['description']}")
        lines.append("")
        manual = manual_entries.get(key) or manual_entries.get(str(rec.get("run_id", "")))
        if manual:
            lines.append(f"Manual: verdict={manual.get('verdict')!r} misreads={manual.get('misreads') or []} notes={manual.get('notes', '')!r}")
        else:
            lines.append("Manual: *(not yet filled in manual_review.json)*")
        lines.append("")
        lines.append("Answer:")
        lines.append("")
        lines.append("```text")
        lines.append(str(rec.get("answer", "")))
        lines.append("```")
        lines.append("")
    return "\n".join(lines)


def render_manual_template(runs: list[dict[str, Any]]) -> dict[str, Any]:
    return {
        "schema": MANUAL_SCHEMA,
        "reviewer": "",
        "reviewed_at": "",
        "notes": "",
        "verdict_values": ["correct", "partial", "incorrect"],
        "runs": {
            run_key(record): {
                "run_id": record.get("run_id", ""),
                "task": record.get("task", ""),
                "arm": record.get("arm", ""),
                "run": record.get("run"),
                "verdict": "",
                "misreads": [],
                "notes": "",
            }
            for record in runs
        },
    }


# ---------------------------------------------------------------------------
# CLI
# ---------------------------------------------------------------------------


def _write_json(path: Path, value: Any) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def score_run_directory(runs_path: Path, out_dir: Path, manual_path: Path | None = None) -> dict[str, Any]:
    runs = load_runs(runs_path)
    meta = load_meta(runs_path)
    manual_entries: dict[str, dict[str, Any]] = {}
    manual_info: dict[str, Any] = {}
    if manual_path is None:
        candidate = runs_path.parent / "manual_review.json"
        if candidate.is_file():
            manual_path = candidate
    if manual_path is not None:
        manual_entries, manual_info = load_manual(manual_path)
    merged = merge_runs(runs, manual_entries)
    summary = build_summary(runs, merged, manual_entries, manual_info, meta, runs_path, manual_path)
    out_dir.mkdir(parents=True, exist_ok=True)
    _write_json(out_dir / "summary.json", summary)
    (out_dir / "summary.md").write_text(render_summary_md(summary), encoding="utf-8")
    (out_dir / "review.md").write_text(render_review_md(runs, merged, manual_entries), encoding="utf-8")
    _write_json(out_dir / "manual_review.template.json", render_manual_template(runs))
    with (out_dir / "runs_scored.jsonl").open("w", encoding="utf-8") as fh:
        for row in merged:
            rec = row["record"]
            merged_rec = {
                "key": row["key"],
                "arm": rec.get("arm"),
                "task": rec.get("task"),
                "run": rec.get("run"),
                "run_id": rec.get("run_id"),
                "recheck": row["recheck"],
                "runner_auto": rec.get("auto"),
                "manual_reviewed": row["manual_reviewed"],
                "manual_correct": row["manual_correct"],
                "manual_entry": row["manual_entry"],
            }
            fh.write(json.dumps(merged_rec, ensure_ascii=False) + "\n")
    return summary


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Offline scoring for the P5 read-help A/B")
    parser.add_argument("--runs", required=True, help="path to runs.jsonl produced by the P5 runner")
    parser.add_argument("--manual", help="optional manual_review.json; auto-detected next to runs.jsonl when present")
    parser.add_argument("--out", help="output directory (default: <runs dir>/scored)")
    args = parser.parse_args(argv)
    runs_path = Path(args.runs)
    out_dir = Path(args.out) if args.out else runs_path.parent / "scored"
    manual_path = Path(args.manual) if args.manual else None
    try:
        summary = score_run_directory(runs_path, out_dir, manual_path)
    except (FileNotFoundError, ValueError) as exc:
        print(f"score.py: {exc}", file=sys.stderr)
        return 2
    mr = summary["manual_review"]
    print(
        f"scored {summary['runs']} runs ({summary['kind']}) -> {out_dir} "
        f"| auto correct {summary['overall']['auto_correct']}/{summary['runs']} "
        f"| manual {mr['correct']}/{mr['reviewed']} reviewed | anomalies {len(summary['anomalies'])}"
    )
    for arm in summary["arms"]:
        g = summary["by_arm"][arm]
        print(
            f"  {arm}: auto {g['auto_correct']}/{g['runs']}, misread runs {g['misread_runs']}, "
            f"help used {g['help_used_runs']}/{g['runs']}, avg req {g['avg_request_count']}, "
            f"avg tokens {g['avg_prompt_tokens']}/{g['avg_completion_tokens']}"
        )
    if summary["anomalies"]:
        print(f"  anomalies: {summary['anomaly_counts']}", file=sys.stderr)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
