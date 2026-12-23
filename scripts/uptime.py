"""外部監視。対象ごとに未解決の Actions 作成 Issue を障害状態として扱う。"""
import json
import os
import subprocess
import time
from datetime import datetime, timezone

TARGETS = {
    "Web": "https://track-talk.netlify.app/",
    "API": "https://track-talk-api-274141774717.asia-northeast1.run.app/health",
}


def probe(url):
    # 転送は Web の / → /coaching を許容。応答本文・エラー詳細は出力しない。
    result = subprocess.run(
        ["curl", "--disable", "--silent", "--location", "--max-redirs", "3",
         "--proto", "=https", "--max-time", "12", "--output", "/dev/null",
         "--write-out", "%{http_code}", url],
        capture_output=True, text=True, check=False,
    )
    if result.returncode == 28:
        return "タイムアウト"
    if result.returncode:
        return "接続失敗"
    return f"HTTP {int(result.stdout)}"


def check(url):
    for attempt in range(3):
        if attempt:
            time.sleep(15)
        status = probe(url)
        if status == "HTTP 200":
            break
    return status


def github(*args):
    result = subprocess.run(["gh", "api", *args], check=True,
                            capture_output=True, text=True, timeout=20)
    return json.loads(result.stdout)


def incidents(path):
    result = {}
    page = 1
    while True:
        items = github(path + "?state=open&creator=github-actions%5Bbot%5D"
                       f"&per_page=100&page={page}")
        for issue in items:
            if "pull_request" not in issue and issue["user"]["login"] == "github-actions[bot]":
                result[issue["title"]] = issue["number"]
        if len(items) < 100:
            return result
        page += 1


def report(path, active, target, status):
    title = f"[死活監視] {target} 異常"
    number = active.get(title)
    stamp = datetime.now(timezone.utc).isoformat(timespec="seconds")
    message = f"{target} / {stamp} / {status}"
    print(message, flush=True)
    if status != "HTTP 200":
        if not number:
            github(path, "-f", f"title={title}", "-f",
                   f"body={message}（3回連続失敗）。復旧時に自動で閉じます。docs/uptime.md を参照。")
    elif number:
        # 1回の更新で復旧通知と状態変更を行い、途中失敗による二重投稿を防ぐ。
        github(f"{path}/{number}", "--method", "PATCH", "-f", "state=closed",
               "-f", f"title=[死活監視] 復旧 {message}")


def main():
    path = f"repos/{os.environ['GITHUB_REPOSITORY']}/issues"
    active = incidents(path)
    failed = False
    for target, url in TARGETS.items():
        try:
            report(path, active, target, check(url))
        except (OSError, subprocess.SubprocessError, ValueError):
            print(f"{target} 監視処理または通知に失敗")
            failed = True
    if failed:
        raise SystemExit(1)


if __name__ == "__main__":
    main()
