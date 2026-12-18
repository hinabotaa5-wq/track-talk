#!/usr/bin/env bash
# CI の api ジョブと同じ条件で API のテストを回す（本体 #1977 フェーズ1）。
# push 前にこれを通す。CI の api ジョブもこのスクリプトを使う。
#
#   bash scripts/ci-api.sh                 # 全パッケージ
#   bash scripts/ci-api.sh ./internal/migrate   # パッケージを絞る（apps/api からの相対）
#
# - DATABASE_URL の DB に接続できなければ、テストを始めずに失敗する（スキップで成功扱いにしない）。
# - DB が無いことを理由にスキップしたテストが1件でもあれば失敗する。
#   多くの DB 付きテストは接続できないと t.Skip するため、`go test ./...` だけではローカルで「通った」ように見える。
# - DB と関係のないスキップ（外部サービスの検証用など）は件数と名前を表示するだけで、失敗にはしない。
# - 環境変数は CI と同じ値を既定にする。DATABASE_URL は 127.0.0.1 のローカル DB だけを受け付ける。
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
export DATABASE_URL="${DATABASE_URL:-postgres://tracktalk:tracktalk@127.0.0.1:5432/tracktalk?sslmode=disable}"
export SUPABASE_JWT_SECRET="${SUPABASE_JWT_SECRET:-test-jwt-secret-for-ci-only}"
export SUPABASE_JWT_AUD="${SUPABASE_JWT_AUD:-authenticated}"
export CORS_ORIGINS="${CORS_ORIGINS:-http://localhost:3000}"

case "$DATABASE_URL" in
  *@127.0.0.1:*|*@localhost:*) ;;
  *) echo "ci-api: DATABASE_URL はローカルの DB（127.0.0.1 / localhost）だけを指定してください" >&2; exit 2 ;;
esac

if ! python3 - "$DATABASE_URL" <<'PY'
import socket, sys, urllib.parse
u = urllib.parse.urlparse(sys.argv[1])
try:
    socket.create_connection((u.hostname, u.port or 5432), timeout=3).close()
except OSError as e:
    print(f"ci-api: DB に接続できません（{u.hostname}:{u.port or 5432}）: {e}", file=sys.stderr)
    sys.exit(1)
PY
then
  echo "ci-api: DB を起動してから実行してください（make db、または PG16 を起動）。DB なしでは成功扱いにしません。" >&2
  exit 1
fi

pkgs=("$@")
[ ${#pkgs[@]} -eq 0 ] && pkgs=(./...)
log=$(mktemp)
trap 'rm -f "$log"' EXIT
cd "$root/apps/api"
set +e
go test -json -timeout 30m "${pkgs[@]}" > "$log"
status=$?
set -e

python3 - "$log" "$status" <<'PY'
import json, re, sys
path, status = sys.argv[1], int(sys.argv[2])
db = re.compile(r"postgres|database|DATABASE_URL|connect|pgx|dial tcp", re.I)
out, skipped, failed, passed = {}, [], [], 0
with open(path, encoding="utf-8") as f:
    for line in f:
        try:
            ev = json.loads(line)
        except ValueError:
            sys.stdout.write(line)  # ビルドエラーなど JSON でない出力はそのまま見せる
            continue
        key = (ev.get("Package"), ev.get("Test"))
        if ev.get("Action") == "output":
            out.setdefault(key, []).append(ev.get("Output", ""))
        elif ev.get("Action") == "skip" and ev.get("Test"):
            skipped.append(key)
        elif ev.get("Action") == "fail" and ev.get("Test"):
            failed.append(key)
        elif ev.get("Action") == "pass" and ev.get("Test"):
            passed += 1
for key in failed:
    print("".join(out.get(key, [])), end="")
db_skips = [k for k in skipped if db.search("".join(out.get(k, [])))]
other = [k for k in skipped if k not in db_skips]
print(f"ci-api: passed={passed} failed={len(failed)} skipped={len(skipped)}（DB 理由={len(db_skips)}・その他={len(other)}）")
for pkg, test in other:
    print(f"  skip（DB と無関係）: {pkg} {test}")
for pkg, test in db_skips:
    reason = [l.strip() for l in "".join(out.get((pkg, test), [])).splitlines() if l.strip() and not l.strip().startswith(("---", "==="))]
    print(f"  skip（DB 理由・失敗扱い）: {pkg} {test}: {reason[0] if reason else ''}")
if status != 0 or failed:
    sys.exit(status or 1)
if db_skips:
    print("ci-api: DB が無いことを理由にスキップしたテストがあります。DB 必須モードでは失敗にします。", file=sys.stderr)
    sys.exit(1)
PY
