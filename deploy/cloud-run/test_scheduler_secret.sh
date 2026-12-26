#!/usr/bin/env bash
# 実サービスには接続しない。テスト用の文字列だけで参照・平文・未設定・失敗を確認する。
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cat > "$work/gcloud" <<'STUB'
#!/usr/bin/env bash
# 作成した値はログに書き出さない。
if [[ "$*" == "scheduler jobs create"* ]]; then
  for arg in "$@"; do
    case "$arg" in
      X-*=test-*) echo "$arg" >> "$STUB_LOG" ;;
      X-*=*) echo "header-set" >> "$STUB_LOG" ;;
    esac
  done
  exit 0
fi
echo "$*" >> "$STUB_LOG"
case "$*" in
  "run services describe"*--format=json*)
    printf '{"spec":{"template":{"spec":{"serviceAccountName":"test@example.test","containers":[{"env":[%s]}]}}}}' "$STUB_ENV" ;;
  "run services describe"*) echo https://api.example.test ;;
  "secrets create"*)
    [[ "$*" == *"--data-file=-"* && $(wc -c) == 64 ]] || exit 2
    [[ ${FAIL_STAGE:-} != create ]] || exit 1 ;;
  "secrets add-iam-policy-binding"*) [[ ${FAIL_STAGE:-} != iam ]] || exit 1 ;;
  "secrets versions access"*) echo test-reference ;;
  "scheduler jobs describe"*) exit 1 ;;
esac
STUB
chmod +x "$work/gcloud"
export PATH="$work:$PATH" PROJECT_ID=test-project STUB_LOG="$work/log"
run_job() {
  : > "$STUB_LOG"
  STUB_ENV="$1" bash "$here/$job.sh" >"$work/output" 2>&1
}
for job in security-check coaching-tick monthly-reminder; do
  case $job in
    security-check) name=SECURITY_CHECK_SECRET; header=X-Security-Check-Secret ;;
    coaching-tick) name=COACHING_TICK_SECRET; header=X-Coaching-Tick-Secret ;;
    monthly-reminder) name=REMINDER_SECRET; header=X-Reminder-Secret ;;
  esac
  run_job '{"name":"'"$name"'","valueFrom":{"secretKeyRef":{"name":"fixture","key":"3"}}}'
  grep -qF 'secrets versions access 3 --secret fixture' "$STUB_LOG"
  grep -qF "$header=test-reference" "$STUB_LOG"
  if grep -qF 'run services update' "$STUB_LOG" || grep -qF test-reference "$work/output"; then exit 1; fi

  run_job '{"name":"'"$name"'","value":"test-existing"}'
  grep -qF "$header=test-existing" "$STUB_LOG"
  if grep -qF 'run services update' "$STUB_LOG" || grep -qF test-existing "$work/output"; then exit 1; fi

  if run_job '{"name":"'"$name"'","valueFrom":{"secretKeyRef":{}}}'; then exit 1; fi
  if grep -Eq 'run services update|scheduler jobs' "$STUB_LOG"; then exit 1; fi

  run_job ''
  secret="track-talk-api-${name,,}"
  secret=${secret//_/-}
  grep -qF "secrets create $secret " "$STUB_LOG"
  grep -qF -- "--member=serviceAccount:test@example.test --role=roles/secretmanager.secretAccessor" "$STUB_LOG"
  grep -qF -- "--set-secrets $name=$secret:1" "$STUB_LOG"
  grep -qF header-set "$STUB_LOG"
  if grep -qF -- '--update-env-vars' "$STUB_LOG"; then exit 1; fi
  run_job '{"name":"OTHER","valueFrom":{"secretKeyRef":{"name":"other"}}}'
  grep -qF -- "--update-secrets $name=$secret:1" "$STUB_LOG"
  for failure in create iam; do
    if FAIL_STAGE=$failure run_job ''; then exit 1; fi
    if grep -Eq 'run services update|scheduler jobs|--update-env-vars|header-set' "$STUB_LOG"; then exit 1; fi
    grep -qF 'Secret Manager API' "$work/output"
  done
  echo "$job OK"
done
