#!/usr/bin/env bash
# 実サービスには接続しない。テスト用の文字列だけで参照・平文・未設定・失敗を確認する。
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cat > "$work/gcloud" <<'STUB'
#!/usr/bin/env bash
echo "$*" >> "$STUB_LOG"
case "$*" in
  "run services describe"*--format=json*)
    printf '{"spec":{"template":{"spec":{"containers":[{"env":[%s]}]}}}}' "$STUB_ENV" ;;
  "run services describe"*) echo https://api.example.test ;;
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
  grep -qF -- "--update-env-vars $name=" "$STUB_LOG"
  echo "$job OK"
done
