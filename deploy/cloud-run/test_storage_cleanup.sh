#!/usr/bin/env bash
# storage-cleanup.sh のテスト（本体 #2017）。gcloud をスタブにして、呼び出しの引数だけを確かめる。
# 秘密の値はテスト用の固定文字列だけを使う。
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
fail=0
ng() { echo "NG: $*" >&2; fail=1; }

mkdir -p "$work/bin"
cat > "$work/bin/gcloud" <<'STUB'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$STUB_LOG"
case "$*" in
  "secrets create"*|"secrets add-iam-policy-binding"*) [[ "$2" != "${STUB_FAIL:-}" ]] || exit 1 ;;
  "run services describe track-talk-api"*) cat "$STUB_SERVICE" ;;
  "secrets versions access"*) printf '%s\n' "ref-secret-test-value" ;;
  "scheduler jobs describe"*) [ "${STUB_JOB_EXISTS:-1}" = 1 ] || exit 1 ;;
esac
STUB
chmod +x "$work/bin/gcloud"

service() { # $1: env の JSON 配列
  printf '{"spec":{"template":{"spec":{"serviceAccountName":"test-runner","containers":[{"env":%s}]}}},"status":{"url":"https://api.example.test"}}' "$1" > "$work/service.json"
}

# run <ケース名> <期待する終了コード> [引数...]：出力は $work/out、呼び出しは $work/log
run() {
  local name=$1 want=$2; shift 2
  : > "$work/log"
  set +e
  PATH="$work/bin:$PATH" STUB_LOG="$work/log" STUB_SERVICE="$work/service.json" PROJECT_ID=test-project \
    bash "$here/storage-cleanup.sh" "$@" > "$work/out" 2>&1
  local got=$?
  set -e
  [ "$got" = "$want" ] || ng "$name: exit $got, want $want: $(cat "$work/out")"
}
has() { grep -qF -- "$1" "$work/log" || ng "$2: '$1' が呼ばれていない"; }
lacks() { if grep -qF -- "$1" "$work/log"; then ng "$2: '$1' が呼ばれた"; fi; }
quiet() { if grep -qF -- "$1" "$work/out"; then ng "$2: 秘密の値が出力に出た"; fi; }

# 1. Secret Manager 参照：API の環境変数は変えず、参照先の値をヘッダーに使う。
service '[{"name":"STORAGE_CLEANUP_SECRET","valueFrom":{"secretKeyRef":{"name":"storage-cleanup-secret","key":"3"}}}]'
run secretref 0
lacks "run services update" secretref
has "secrets versions access 3 --secret storage-cleanup-secret" secretref
has "--update-headers X-Storage-Cleanup-Secret=ref-secret-test-value" secretref
has "--max-retry-attempts 2 --min-backoff 300s --max-backoff 900s" secretref
quiet ref-secret-test-value secretref

# 2. 平文の値：従来どおり同じ値を使い、API は変えない。
service '[{"name":"STORAGE_CLEANUP_SECRET","value":"plain-secret-test-value"}]'
run plain 0
lacks "run services update" plain
lacks "secrets versions access" plain
has "X-Storage-Cleanup-Secret=plain-secret-test-value" plain
quiet plain-secret-test-value plain

# 3. 未設定・引数なし：何も変えずに止まる。
service '[{"name":"OTHER","value":"x"}]'
run missing 3
lacks "run services update" missing
lacks "scheduler jobs" missing
lacks "services enable" missing

# 4. 未設定・--create-secret：API に入れてからジョブを作る（無ければ create と --headers）。
STUB_JOB_EXISTS=0 run create 0 --create-secret
has "run services update track-talk-api" create
has "scheduler jobs create http track-talk-storage-cleanup" create
has "--headers X-Storage-Cleanup-Secret=" create
if grep -q "X-Storage-Cleanup-Secret=" "$work/out"; then ng "create: 秘密の値が出力に出た"; fi

has "--data-file=-" create
has "roles/secretmanager.secretAccessor" create
has "--set-secrets STORAGE_CLEANUP_SECRET=track-talk-api-storage-cleanup-secret:1" create
lacks "--update-env-vars" create
for stage in create add-iam-policy-binding; do
  STUB_FAIL=$stage run "$stage" 1 --create-secret
  lacks "run services update" "$stage"
  lacks "scheduler jobs" "$stage"
done

# 5. --retry-only：再試行だけを更新し、API・ヘッダーには触れない。
service '[{"name":"STORAGE_CLEANUP_SECRET","valueFrom":{"secretKeyRef":{"name":"storage-cleanup-secret"}}}]'
run retry 0 --retry-only
has "scheduler jobs update http track-talk-storage-cleanup --project test-project --location asia-northeast1 --max-retry-attempts 2 --min-backoff 300s --max-backoff 900s --quiet" retry
lacks "run services" retry
lacks "secrets versions access" retry
lacks "X-Storage-Cleanup-Secret" retry

# 6. retention-notices には --retry-only を使えない。再試行も付けない。
TRACKTALK_STORAGE_JOB=retention-notices run retry-retention 1 --retry-only
lacks "scheduler jobs update" retry-retention
TRACKTALK_STORAGE_JOB=retention-notices run retention 0
has "scheduler jobs update http track-talk-retention-notices" retention
lacks "--max-retry-attempts" retention
has "secrets versions access latest --secret storage-cleanup-secret" retention

# 7. 知らない引数は何もせず止まる。
run unknown 1 --force
lacks "run services" unknown

[ "$fail" = 0 ] && echo "test_storage_cleanup: ok"
exit "$fail"
