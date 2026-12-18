#!/usr/bin/env bash
# デプロイ用イメージを手元でビルドする前の検査（読み取り専用）。
# 背景: 2026-12-13、Git管理外の旧migrationがCOPY . .経由で混入し
#       db-migrate checkが失敗した。再発防止としてビルド直前に必ず流す。
set -u

fail=0
err() { echo "NG: $*" >&2; fail=1; }

root=$(git rev-parse --show-toplevel 2>/dev/null) || { echo "NG: gitリポジトリ外で実行されている" >&2; exit 2; }
cd "$root" || exit 2
mig_dir="apps/api/migrations"
counts="deploy/cloud-run/payment-counts/counts.py"
[ -d "$mig_dir" ] || { echo "NG: $mig_dir が無い" >&2; exit 2; }
[ -f "$counts" ] || { echo "NG: $counts が無い" >&2; exit 2; }

echo "HEAD: $(git rev-parse --short HEAD)"

# 1. migrations配下の管理外ファイル（untracked + ignored）
untracked=$(git ls-files --others --exclude-standard -- "$mig_dir")
ignored=$(git ls-files --others -i --exclude-standard -- "$mig_dir")
[ -n "$untracked" ] && err "migrations配下にGit管理外ファイルがある:"$'\n'"$untracked"
[ -n "$ignored" ] && err "migrations配下にignoreされたファイルがある:"$'\n'"$ignored"

# 2. apps/api配下全体の管理外.sql
stray=$(git ls-files --others --exclude-standard -- apps/api | grep '\.sql$' || true)
[ -n "$stray" ] && err "apps/api配下にGit管理外の.sqlがある:"$'\n'"$stray"

# 3. migrations / counts.py の未コミット変更
dirty=$(git status --porcelain -- "$mig_dir" "$counts")
[ -n "$dirty" ] && err "migrationsまたはcounts.pyに未コミット変更がある:"$'\n'"$dirty"

# 4-6. 命名・重複・up/down対（追跡ファイルのみを対象に判定）
listing=$(git ls-files -- "$mig_dir" | grep '\.sql$' || true)
total=$(printf '%s\n' "$listing" | grep -c . || true)
keys=$(printf '%s\n' "$listing" | sed -nE 's#.*/([0-9]{6})_([^/]+)\.(up|down)\.sql$#\1 \2 \3#p')
parsed=$(printf '%s\n' "$keys" | grep -c . || true)
[ "$total" -ne "$parsed" ] && err "命名規則 NNNNNN_<名前>.(up|down).sql に合わない.sqlがある"
dup=$(printf '%s\n' "$keys" | awk '{print $1" "$3}' | sort | uniq -d)
[ -n "$dup" ] && err "同一番号×方向の重複がある:"$'\n'"$dup"
multiname=$(printf '%s\n' "$keys" | awk '{print $1" "$2}' | sort -u | awk '{print $1}' | uniq -d)
[ -n "$multiname" ] && err "同一番号に複数の名前がある:"$'\n'"$multiname"
unpaired=$(printf '%s\n' "$keys" | awk '{print $1" "$3}' | sort -u | awk '{c[$1]++} END {for (k in c) if (c[k] != 2) print k}' | sort)
[ -n "$unpaired" ] && err "up/downが揃っていない番号がある:"$'\n'"$unpaired"

# 7. payment-counts の想定版は最大migration番号から導く（本体 #1977）。counts.py に数字を書き戻していないか
maxver=$(printf '%s\n' "$keys" | awk '{print $1}' | sort | tail -n 1)
expected=$(bash scripts/latest-migration.sh 2>/dev/null || true)
if [ -z "$expected" ]; then
  err "scripts/latest-migration.sh で最大migration番号を出せない"
elif [ "$expected" -ne "$((10#$maxver))" ]; then
  err "scripts/latest-migration.sh=$expected が最大migration番号 $maxver と一致しない"
fi
grep -nE '^EXPECTED_MIGRATION[[:space:]]*=[[:space:]]*[0-9]' "$counts" >/dev/null && err "$counts に EXPECTED_MIGRATION の数字が直書きされている（ビルド時に --build-arg で渡す）"

# 8. 記録用サマリ
versions=$(printf '%s\n' "$keys" | awk '{print $1}' | sort -u | grep -c . || true)
echo "migrations: SQL ${total}件 / ${versions}版 / 最大番号 ${maxver} / EXPECTED_MIGRATION ${expected:-不明}（payment-counts は --build-arg EXPECTED_MIGRATION=${expected:-?} でビルド）"

if [ "$fail" -ne 0 ]; then
  echo "preflight NG: ビルド・push・ジョブ差し替えに進まないこと" >&2
  exit 1
fi
echo "preflight OK"
# デプロイ後の必須手順（docs/cloud-run-deploy.md「payment-counts の結果確認」）。
# payment-counts は失敗通知が来ないため、結果確認が唯一の検知経路。
echo "reminder: デプロイ後は payment-counts を実行し、result=clear・migration.version一致・dirty=false・孤児全カテゴリ0を確認して ops STATE に記録するまでデプロイ完了としないこと"
