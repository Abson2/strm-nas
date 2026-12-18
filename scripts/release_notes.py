#!/usr/bin/env python3
"""从 CHANGELOG.md 提取指定版本的发布说明。

用法：python3 scripts/release_notes.py 0.1.0
找不到对应版本时输出为空，发布工作流会回退到 GitHub 自动生成说明。
"""

import re
import sys


def main() -> int:
    if len(sys.argv) != 2:
        print("用法：release_notes.py <version>", file=sys.stderr)
        return 2
    version = sys.argv[1].strip().lstrip("vV")
    if not version:
        return 0
    try:
        with open("CHANGELOG.md", encoding="utf-8") as f:
            text = f.read()
    except FileNotFoundError:
        return 0
    pattern = re.compile(
        r"^##\s+\[?v?" + re.escape(version) + r"\]?[^\n]*\n(.*?)(?=^##\s+|\Z)",
        re.MULTILINE | re.DOTALL,
    )
    m = pattern.search(text)
    if not m:
        return 0
    body = m.group(1).strip()
    if body:
        print(body)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
