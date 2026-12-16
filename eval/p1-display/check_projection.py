#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Run the P1 display projection checks without adding a Go package.

Current-applicable scope (default):
  - TestP1OperatorAPIMatchesRealRevisions is the current check: real
    retrieval.Revisions output for the fixed operator scenarios must match the
    frozen O material. It must pass.
  - TestP1SessionMaterialDriftDiagnostic is a historical S-side diagnostic. The
    frozen 2026-12-14 S material predates 6.19 (declared_confidence default and
    claim_hash semantics changed), so the current board.ForPrompt /
    WorkingContext projection no longer matches it. It is skipped by default
    with an explicit reason; pass --include-historical-s to observe the drift
    (expected to fail until S material is re-frozen from current projection).
    S material must not be used as current evidence before then.

The repo gate requires every Go package to live under cmd/ or internal/, so the
real-Saker-projection test lives as `projection_consistency_test.go.txt` here
and is injected into `internal/retrieval` with `go test -overlay` (the pattern
docs/06 §4 uses). No product file is written and no model/network/key is used.

    python eval/p1-display/check_projection.py
    python eval/p1-display/check_projection.py --include-historical-s
"""

from __future__ import annotations

import argparse
import json
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parent.parent
SOURCE = HERE / "projection_consistency_test.go.txt"
VIRTUAL_TARGET = "internal/retrieval/p1_display_consistency_test.go"
TEST_PATTERN = "^TestP1"
CURRENT_TEST = "TestP1OperatorAPIMatchesRealRevisions"
HISTORICAL_TEST = "TestP1SessionMaterialDriftDiagnostic"
HISTORICAL_ENV = "P1_DISPLAY_S_HISTORICAL"


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        description=(
            "用 go test -overlay 运行 P1 投影检查（离线，不需要密钥）：默认只做当前可适用的 "
            "O 侧操作员投影检查，历史 S 侧材料漂移诊断显式跳过。"
        ),
    )
    parser.add_argument("--go", default="go", help="Go 可执行文件（默认 go）")
    parser.add_argument("--timeout", type=float, default=120.0, help="go test 超时秒数")
    parser.add_argument("--quiet", action="store_true", help="成功时不打印 go test 输出")
    parser.add_argument(
        "--include-historical-s",
        action="store_true",
        help=(
            "同时运行历史 S 侧材料漂移诊断（冻结材料为 2026-12-14、6.19 前版本；"
            "当前投影不同，预期失败；重新冻结材料前不能把 S 当当前证据）"
        ),
    )
    args = parser.parse_args(argv)

    if not SOURCE.exists():
        print(f"错误：找不到 {SOURCE}", file=sys.stderr)
        return 2
    if shutil.which(args.go) is None:
        print(f"错误：找不到 Go 可执行文件 {args.go!r}；本检查需要 Go 工具链（离线）。", file=sys.stderr)
        return 2

    target = (ROOT / VIRTUAL_TARGET).resolve()
    source = SOURCE.resolve()
    if target.exists():
        print(
            f"错误：{VIRTUAL_TARGET} 已存在；为避免覆盖产品文件，本检查拒绝继续。",
            file=sys.stderr,
        )
        return 2

    with tempfile.TemporaryDirectory(prefix="p1-display-overlay-") as tmp:
        overlay_path = Path(tmp) / "overlay.json"
        overlay = {"Replace": {str(target): str(source)}}
        overlay_path.write_text(json.dumps(overlay), encoding="utf-8")
        command = [
            args.go, "test", f"-overlay={overlay_path}", f"-run={TEST_PATTERN}",
            "-count=1", "-v", "./internal/retrieval",
        ]
        # Do not let an inherited env silently turn the historical diagnostic
        # into a default check; it runs only when this invocation asks for it.
        env = os.environ.copy()
        env.pop(HISTORICAL_ENV, None)
        if args.include_historical_s:
            env[HISTORICAL_ENV] = "1"
        try:
            proc = subprocess.run(
                command, cwd=str(ROOT), env=env, capture_output=True, text=True,
                encoding="utf-8", errors="replace", timeout=args.timeout,
            )
        except subprocess.TimeoutExpired:
            print(f"错误：go test 超过 {args.timeout}s 未结束", file=sys.stderr)
            return 2

        current_passed = f"--- PASS: {CURRENT_TEST}" in proc.stdout
        historical_skipped = f"--- SKIP: {HISTORICAL_TEST}" in proc.stdout
        historical_failed = f"--- FAIL: {HISTORICAL_TEST}" in proc.stdout

        if not args.quiet or proc.returncode != 0:
            if proc.stdout:
                print(proc.stdout.rstrip())
            if proc.stderr:
                print(proc.stderr.rstrip(), file=sys.stderr)

        if proc.returncode == 0:
            if not current_passed:
                print(
                    f"[fail] 当前可适用的 O 侧投影测试 {CURRENT_TEST} 没有通过；见上方 go test 输出。",
                    file=sys.stderr,
                )
                return 1
            if args.include_historical_s:
                print(
                    "[ok] current-applicable O-side operator projection matches current code; "
                    "historical S drift diagnostic also passed (frozen S material may have been "
                    "re-frozen; re-check 6.19 scope before treating S as current evidence)"
                )
            else:
                if not historical_skipped:
                    print(
                        f"[fail] 历史 S 侧诊断 {HISTORICAL_TEST} 没有按默认口径跳过；"
                        "请检查测试过滤或环境变量。",
                        file=sys.stderr,
                    )
                    return 1
                print(
                    "[ok] current-applicable P1 projection check passed: O-side operator revisions "
                    "match current code; historical S-side session-material drift diagnostic skipped "
                    "(frozen 2026-12-14 S material predates 6.19; current projection differs; "
                    "re-freeze + re-run required before using S as current evidence)"
                )
            return 0

        if args.include_historical_s and current_passed and historical_failed:
            print(
                "[drift] historical S material differs from current projection (expected after 6.19); "
                "current-applicable O-side operator projection passed. S material is 2026-12-14 history "
                "only; re-freeze + re-run before using it as current evidence.",
                file=sys.stderr,
            )
        elif current_passed:
            print(
                "[fail] historical S diagnostic failed; run with --include-historical-s to see "
                "whether this is the known 6.19 drift.",
                file=sys.stderr,
            )
        else:
            print(
                "[fail] current-applicable P1 projection check failed; see go test output above.",
                file=sys.stderr,
            )
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
