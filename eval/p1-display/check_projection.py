#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Run the P1 display projection consistency test without adding a Go package.

The repo gate requires every Go package to live under cmd/ or internal/, so the
real-Saker-projection test lives as `projection_consistency_test.go.txt` here
and is injected into `internal/retrieval` with `go test -overlay` (the pattern
docs/06 §4 uses). No product file is written and no model/network/key is used.

    python eval/p1-display/check_projection.py
"""

from __future__ import annotations

import argparse
import json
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


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        description="用 go test -overlay 运行真实 Saker 投影 → 固定材料的一致性测试（离线，不需要密钥）。",
    )
    parser.add_argument("--go", default="go", help="Go 可执行文件（默认 go）")
    parser.add_argument("--timeout", type=float, default=120.0, help="go test 超时秒数")
    parser.add_argument("--quiet", action="store_true", help="仅失败时打印 go test 输出")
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
        try:
            proc = subprocess.run(
                command, cwd=str(ROOT), capture_output=True, text=True,
                encoding="utf-8", errors="replace", timeout=args.timeout,
            )
        except subprocess.TimeoutExpired:
            print(f"错误：go test 超过 {args.timeout}s 未结束", file=sys.stderr)
            return 2
        if not args.quiet or proc.returncode != 0:
            if proc.stdout:
                print(proc.stdout.rstrip())
            if proc.stderr:
                print(proc.stderr.rstrip(), file=sys.stderr)
        if proc.returncode == 0:
            print("[ok] 真实 Saker 投影与固定材料一致（overlay 临时注入，未写产品文件）")
            return 0
        print("[fail] 真实 Saker 投影与固定材料不一致，见上方 go test 输出", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
