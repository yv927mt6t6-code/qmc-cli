"""在仓库根目录运行，gosec 版本与 build.yml 一致。

生成候选清单用 python3 .github/audit/gosec-baseline.py --generate > /tmp/gosec.new
核对差异，给新增项逐条补上最后一列的复核理由，再替换清单。CI 只读。
"""

import argparse
import hashlib
import json
import subprocess
import sys
from collections import defaultdict, deque
from pathlib import Path

BASELINE = Path(__file__).with_suffix(".txt")
ROOT = BASELINE.resolve().parents[2]


def scan():
    # 基线只覆盖生产代码。gosec 默认跳过测试文件，单独审计测试需加 -tests，结果不写入此清单。
    # gosec 的退出码 1 同时用于告警和扫描错误。保留完整报告，零告警也要检查加载错误。
    result = subprocess.run(["gosec", "-fmt=json", "./..."], cwd=ROOT, stdout=subprocess.PIPE)
    if result.returncode not in (0, 1) or not result.stdout:
        sys.exit(f"gosec 执行失败，退出码 {result.returncode}")
    report = json.loads(result.stdout)
    if report["Golang errors"] != {}:
        sys.exit(f"gosec 加载 Go 代码失败，涉及 {len(report['Golang errors'])} 个文件")
    issues = report["Issues"]
    if issues is None:
        issues = []
    stats = report["Stats"]
    if (
        not isinstance(issues, list)
        or stats["files"] <= 0
        or stats["found"] != len(issues)
        or result.returncode != int(bool(issues))
    ):
        sys.exit("gosec 扫描统计、告警列表或退出码异常")
    return issues


def key(issue):
    path = Path(issue["file"]).resolve().relative_to(ROOT).as_posix()
    rule = issue["rule_id"]
    # 两个平台 ioctlTermios 的同一处指针转换，共用一个名额。
    if rule == "G103" and path in ("internal/cli/term_darwin.go", "internal/cli/term_linux.go"):
        path = "internal/cli/term_{darwin,linux}.go"

    # 只摘要命中行，不存源码、绝对路径、行号或上下文。这样移行不影响比对。
    span = issue["line"].split("-")
    lines = dict(row.split(":", 1) for row in issue["code"].splitlines())
    code = "\n".join(lines[str(i)].strip() for i in range(int(span[0]), int(span[-1]) + 1))
    digest = hashlib.sha256(code.encode()).hexdigest()[:16]
    details = " ".join(issue["details"].split())
    return "\t".join((rule, issue["severity"], path, details, digest))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--generate", action="store_true", help="输出待复核的候选清单")
    args = parser.parse_args()
    reviewed = defaultdict(deque)
    if not args.generate or BASELINE.exists():
        for n, row in enumerate(BASELINE.read_text(encoding="utf-8").splitlines(), 1):
            finding, _, reason = row.rpartition("\t")
            if finding.count("\t") != 4 or not reason.strip():
                sys.exit(f"{BASELINE.name} 第 {n} 行缺少告警信息或复核理由")
            reviewed[finding].append(reason)

    findings = sorted((key(issue), issue["line"]) for issue in scan())
    added = 0
    for finding, line in findings:
        # 每条存量只能匹配一次，同文件、同描述、同代码的重复告警也会被拦住。
        reason = reviewed[finding].popleft() if reviewed[finding] else ""
        if args.generate:
            print(f"{finding}\t{reason}")
        elif not reason:
            print(f"新增 gosec 告警（同类命中示例行 {line}） {finding}", file=sys.stderr)
            added += 1
    if not args.generate:
        print(f"gosec 扫描发现 {len(findings)} 条告警，新增 {added} 条")
        if added:
            sys.exit(1)


if __name__ == "__main__":
    main()
