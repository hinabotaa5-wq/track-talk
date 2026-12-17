#!/usr/bin/env bash
# 日次の保存期限処理を設定する。API の新しい版を公開してから実行する。
# PROJECT_ID=refined-bolt-493709-a8 bash deploy/cloud-run/storage-cleanup.sh
# 秘密の値は表示せず、既存設定があるときは同じ値を使う。
set -euo pipefail
: "${PROJECT_ID:?PROJECT_ID を指定してください}"
export PROJECT_ID
python3 - <<'PY'
import json, os, secrets, subprocess

project = os.environ['PROJECT_ID']
region = 'asia-northeast1'
mode = os.environ.get('TRACKTALK_STORAGE_JOB', 'cleanup')
jobs = {
    'cleanup': ('track-talk-storage-cleanup', '/internal/storage/cleanup', '0 4 * * *'),
    'retention-notices': ('track-talk-retention-notices', '/internal/storage/retention-notices', '0 3 * * *'),
}
if mode not in jobs:
    raise SystemExit('TRACKTALK_STORAGE_JOB must be cleanup or retention-notices')
job, path, schedule = jobs[mode]
def run(*args):
    return subprocess.run(['gcloud', *args], check=True, text=True, stdout=subprocess.PIPE).stdout

service = json.loads(run('run', 'services', 'describe', 'track-talk-api', '--project', project, '--region', region, '--format=json'))
values = {item['name']: item.get('value', '') for item in service['spec']['template']['spec']['containers'][0].get('env', [])}
secret = values.get('STORAGE_CLEANUP_SECRET') or secrets.token_urlsafe(32)
if not values.get('STORAGE_CLEANUP_SECRET'):
    run('run', 'services', 'update', 'track-talk-api', '--project', project, '--region', region,
        '--update-env-vars', 'STORAGE_CLEANUP_SECRET='+secret, '--quiet')
run('services', 'enable', 'cloudscheduler.googleapis.com', '--project', project)
existing = subprocess.run(['gcloud', 'scheduler', 'jobs', 'describe', job, '--project', project, '--location', region], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode == 0
action = 'update' if existing else 'create'
headers_flag = '--update-headers' if existing else '--headers'
args = ['scheduler', 'jobs', action, 'http', job, '--project', project, '--location', region,
    '--schedule', schedule, '--time-zone', 'Asia/Tokyo',
    '--uri', service['status']['url']+path, '--http-method', 'POST',
    headers_flag, 'X-Storage-Cleanup-Secret='+secret, '--attempt-deadline', '180s', '--quiet']
if mode == 'cleanup':
    # 日次の削除は段ごとに冪等（消えた物は消し直さない）なので、再実行しても二重に消さない。
    # 一過性の失敗を翌日まで持ち越さないよう、5〜15分あけて2回まで再試行する（本体 #1979）。
    # 再試行も含めて失敗が続けば、API が運営者へ知らせる（docs/storage-cleanup.md）。retention-notices には付けない。
    args += ['--max-retry-attempts', '2', '--min-backoff', '300s', '--max-backoff', '900s']
run(*args)
print(f'{job}: {schedule} (Asia/Tokyo)')
PY
