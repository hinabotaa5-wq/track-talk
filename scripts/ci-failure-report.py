#!/usr/bin/env python3
"""直近のマージ済み PR について、CI の初回結果・失敗ジョブ・再 push 回数・全緑までの時間を数える（本体 #1977 フェーズ0）。

使い方:
    python3 scripts/ci-failure-report.py              # 直近30件のマージ済み PR を Markdown の表で出す
    python3 scripts/ci-failure-report.py --limit 50
    python3 scripts/ci-failure-report.py --format tsv  # 表計算に貼る形

GitHub の読み取りだけを使う（`gh api` の GET のみ。認証は gh に任せ、トークンは読まない・出さない）。
数え方と失敗の分類は docs/ci-failures.md を参照。
"""

from __future__ import annotations

import argparse
import json
import statistics
import subprocess
import sys
from datetime import datetime

REPO = "hinabotaa5-wq/track-talk"
# main の保護で必須にしているチェック。これが全部 success になった時点を「全緑」とする。
REQUIRED = ("api", "e2e", "secrets", "semgrep-cloud-platform/scan", "web", "vault-export")
# 数えないチェック（自動マージ用・解析用で、成否が PR の修正の往復に関係しない）。
IGNORED = {"dependabot-merge"}


def gh(path: str):
    out = subprocess.run(["gh", "api", "-X", "GET", path], check=True, text=True, capture_output=True).stdout
    return json.loads(out)


def ts(value: str | None) -> datetime | None:
    return datetime.fromisoformat(value.replace("Z", "+00:00")) if value else None


def merged_prs(limit: int) -> list[dict]:
    prs, page = [], 1
    while len(prs) < limit:
        batch = gh(f"repos/{REPO}/pulls?state=closed&sort=updated&direction=desc&per_page=100&page={page}")
        if not batch:
            break
        prs += [p for p in batch if p.get("merged_at")]
        page += 1
    prs.sort(key=lambda p: p["merged_at"], reverse=True)
    return prs[:limit]


def pushed_heads(pr: dict) -> list[str]:
    """PR の head として CI が走ったコミット（＝push ごとの先頭）を古い順に返す。
    main の取り込みで入った他 PR のコミットは数えない（それらの CI は元の PR の分）。"""
    branch = pr["head"]["ref"]
    created, merged = pr["created_at"], pr["merged_at"]
    runs, page = [], 1
    while True:
        data = gh(f"repos/{REPO}/actions/runs?event=pull_request&branch={branch}&per_page=100&page={page}")
        runs += data["workflow_runs"]
        if len(data["workflow_runs"]) < 100:
            break
        page += 1
    heads = {}
    for r in runs:
        if created <= r["created_at"] <= merged and r["head_sha"] not in heads:
            heads[r["head_sha"]] = r["created_at"]
    return sorted(heads, key=heads.get)


def check_runs(sha: str) -> list[dict]:
    runs, page = [], 1
    while True:
        data = gh(f"repos/{REPO}/commits/{sha}/check-runs?per_page=100&page={page}")
        runs += data["check_runs"]
        if len(data["check_runs"]) < 100:
            break
        page += 1
    return [r for r in runs if r["name"] not in IGNORED]


def summarize(pr: dict) -> dict:
    commits = gh(f"repos/{REPO}/pulls/{pr['number']}/commits?per_page=100")
    shas = pushed_heads(pr)
    first_start, green_at, first_failed, failures_total = None, None, None, 0
    tested = 0
    for sha in shas:
        runs = check_runs(sha)
        if not runs:
            continue  # push されずに後のコミットと一緒に送られた途中コミット
        tested += 1
        starts = [ts(r["started_at"]) for r in runs if r.get("started_at")]
        if starts and (first_start is None or min(starts) < first_start):
            first_start = min(starts)
        failed = sorted({r["name"] for r in runs if r["conclusion"] in ("failure", "timed_out")})
        if first_failed is None:
            first_failed = failed
        failures_total += 1 if failed else 0
        latest = {}
        for r in runs:  # 同名チェックの再実行は、最後に終わったものを採る
            if r["name"] not in latest or (r.get("completed_at") or "") > (latest[r["name"]].get("completed_at") or ""):
                latest[r["name"]] = r
        if green_at is None and all(latest.get(n, {}).get("conclusion") == "success" for n in REQUIRED):
            done = [ts(latest[n]["completed_at"]) for n in REQUIRED]
            green_at = max(done)
    minutes = round((green_at - first_start).total_seconds() / 60) if green_at and first_start else None
    return {
        "number": pr["number"],
        "title": pr["title"],
        "commits": len(commits),
        "pushes": tested,
        "repush": max(tested - 1, 0),
        "first_failed": first_failed or [],
        "failed_pushes": failures_total,
        "minutes_to_green": minutes,
    }


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--limit", type=int, default=30)
    ap.add_argument("--format", choices=("md", "tsv"), default="md")
    args = ap.parse_args()
    rows = [summarize(p) for p in merged_prs(args.limit)]
    if args.format == "tsv":
        print("pr\tcommits\tpushes\trepush\tfirst_ci\tfirst_failed_jobs\tfailed_pushes\tminutes_to_green\ttitle")
        for r in rows:
            print(f"{r['number']}\t{r['commits']}\t{r['pushes']}\t{r['repush']}\t{'fail' if r['first_failed'] else 'pass'}\t"
                  f"{','.join(r['first_failed'])}\t{r['failed_pushes']}\t{r['minutes_to_green'] if r['minutes_to_green'] is not None else ''}\t{r['title']}")
        return 0
    print("| PR | 初回CI | 初回の失敗ジョブ | push 回数 | 再push | 失敗した push | 全緑まで（分） |")
    print("|---|---|---|---|---|---|---|")
    for r in rows:
        print(f"| #{r['number']} | {'失敗' if r['first_failed'] else '成功'} | {', '.join(r['first_failed']) or '-'} | "
              f"{r['pushes']} | {r['repush']} | {r['failed_pushes']} | {r['minutes_to_green'] if r['minutes_to_green'] is not None else '-'} |")
    n = len(rows)
    first_fail = sum(1 for r in rows if r["first_failed"])
    greens = [r["minutes_to_green"] for r in rows if r["minutes_to_green"] is not None]
    repush = [r["repush"] for r in rows]
    print()
    print(f"- 対象：直近 {n} 件のマージ済み PR")
    print(f"- 初回 CI の失敗率：{first_fail}/{n}（{first_fail * 100 // max(n, 1)}%）")
    print(f"- 再 push 回数：平均 {statistics.mean(repush):.2f}・中央値 {statistics.median(repush)}・最大 {max(repush)}" if repush else "- 再 push 回数：-")
    print(f"- 全緑までの時間（分）：中央値 {statistics.median(greens)}・最大 {max(greens)}" if greens else "- 全緑までの時間：-")
    return 0


if __name__ == "__main__":
    sys.exit(main())
