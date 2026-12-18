#!/usr/bin/env bash
# apps/api/migrations の最大版番号（Git 管理下の *.up.sql のみ）を10進数で1行出す。
# payment-counts の想定版（EXPECTED_MIGRATION）の唯一の正本。手で数字を書き写さない（本体 #1977 フェーズ2）。
set -euo pipefail
root=$(git rev-parse --show-toplevel)
max=$(git -C "$root" ls-files -- apps/api/migrations | sed -nE 's#.*/([0-9]{6})_[^/]+\.up\.sql$#\1#p' | sort | tail -n 1)
[ -n "$max" ] || { echo "latest-migration: apps/api/migrations に *.up.sql が無い" >&2; exit 1; }
echo $((10#$max))
