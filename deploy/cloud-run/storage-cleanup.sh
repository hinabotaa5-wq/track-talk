#!/usr/bin/env bash
# 日次の保存期限処理（Cloud Scheduler のジョブ）を設定する。API の新しい版を公開してから実行する。
#
#   PROJECT_ID=refined-bolt-493709-a8 bash deploy/cloud-run/storage-cleanup.sh                 # ジョブを作る／合わせる
#   PROJECT_ID=... TRACKTALK_STORAGE_JOB=retention-notices bash deploy/cloud-run/storage-cleanup.sh
#   PROJECT_ID=... bash deploy/cloud-run/storage-cleanup.sh --retry-only                       # 再試行の設定だけ付け直す
#   PROJECT_ID=... bash deploy/cloud-run/storage-cleanup.sh --create-secret                    # 秘密が未設定のときだけ新しく作る
#
# 秘密 STORAGE_CLEANUP_SECRET の扱い（本体 #2017）：
# - API（track-talk-api）の環境変数に平文の value があれば、その値をスケジューラのヘッダーに使う。
# - Secret Manager の参照（valueFrom.secretKeyRef）なら設定済みとみなし、API の環境変数は変えない。
#   ヘッダーに入れる値は参照先の Secret Manager から読む。
# - どちらも無いときは、何も変えずに止まる。新しく作って API に入れるのは --create-secret を付けたときだけ。
# - 秘密の値は表示しない。
# --retry-only は cleanup ジョブの再試行（2回・5〜15分）だけを更新し、API・ヘッダーには触れない。
set -euo pipefail
: "${PROJECT_ID:?PROJECT_ID を指定してください}"
export PROJECT_ID
export SCHEDULER_HELPER="$(dirname "$0")/scheduler-secret.sh"
python3 - "$@" <<'PY'
import json, os, subprocess, sys

project = os.environ['PROJECT_ID']
region = 'asia-northeast1'
mode = os.environ.get('TRACKTALK_STORAGE_JOB', 'cleanup')
args = sys.argv[1:]
unknown = [a for a in args if a not in ('--retry-only', '--create-secret')]
if unknown:
    raise SystemExit('unknown option: ' + ' '.join(unknown) + '（--retry-only / --create-secret）')
retry_only = '--retry-only' in args
create_secret = '--create-secret' in args
jobs = {
    'cleanup': ('track-talk-storage-cleanup', '/internal/storage/cleanup', '0 4 * * *'),
    'retention-notices': ('track-talk-retention-notices', '/internal/storage/retention-notices', '0 3 * * *'),
}
if mode not in jobs:
    raise SystemExit('TRACKTALK_STORAGE_JOB must be cleanup or retention-notices')
job, path, schedule = jobs[mode]
# 日次の削除は段ごとに冪等（消えた物は消し直さない）なので、再実行しても二重に消さない。
# 一過性の失敗を翌日まで持ち越さないよう、5〜15分あけて2回まで再試行する（本体 #1979）。
# 再試行も含めて失敗が続けば、API が運営者へ知らせる（docs/storage-cleanup.md）。retention-notices には付けない。
retry = ['--max-retry-attempts', '2', '--min-backoff', '300s', '--max-backoff', '900s']


def run(*argv):
    return subprocess.run(['gcloud', *argv], check=True, text=True, stdout=subprocess.PIPE).stdout


def job_exists():
    return subprocess.run(['gcloud', 'scheduler', 'jobs', 'describe', job, '--project', project, '--location', region],
                          stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode == 0


if retry_only:
    if mode != 'cleanup':
        raise SystemExit('--retry-only は cleanup ジョブだけに使えます（retention-notices には再試行を付けない）')
    if not job_exists():
        raise SystemExit(f'{job} がありません。先に引数なしで実行してジョブを作ってください')
    run('scheduler', 'jobs', 'update', 'http', job, '--project', project, '--location', region, *retry, '--quiet')
    print(f'{job}: retry updated (2 attempts, 300s-900s); headers and API unchanged')
    raise SystemExit(0)

service = json.loads(run('run', 'services', 'describe', 'track-talk-api', '--project', project, '--region', region, '--format=json'))
env = {item['name']: item for item in service['spec']['template']['spec']['containers'][0].get('env', [])}
item = env.get('STORAGE_CLEANUP_SECRET')
ref = (item or {}).get('valueFrom', {}).get('secretKeyRef') if item else None
if item and item.get('value'):
    secret = item['value']
    source = 'plain'
elif ref and ref.get('name'):
    # Secret Manager の参照。API の環境変数はそのまま使い、ヘッダーの値は参照先から読む。
    secret = run('secrets', 'versions', 'access', ref.get('key') or 'latest', '--secret', ref['name'], '--project', project)
    secret = secret.rstrip('\n')
    if not secret:
        raise SystemExit('Secret Manager の参照先から値を読めませんでした。API と Scheduler は変更していません')
    source = 'secret-manager'
elif create_secret:
    result = subprocess.run(['bash', '-ec', """
        source "$SCHEDULER_HELPER"
        REGION=asia-northeast1
        API=track-talk-api
        load_scheduler_secret STORAGE_CLEANUP_SECRET
        printf '%s' "$SECRET"
    """], stdout=subprocess.PIPE, text=True)
    if result.returncode or not result.stdout:
        raise SystemExit(1)
    secret = result.stdout
    source = 'created'
else:
    print('STORAGE_CLEANUP_SECRET が API（track-talk-api）に設定されていません（平文・Secret Manager 参照のどちらも無い）。', file=sys.stderr)
    print('何も変更していません。新しく作って API に入れるときは --create-secret を付けて実行してください。', file=sys.stderr)
    print('Secret Manager で管理する場合は、API の環境変数を参照として設定してから、引数なしで実行し直してください。', file=sys.stderr)
    raise SystemExit(3)

run('services', 'enable', 'cloudscheduler.googleapis.com', '--project', project)
existing = job_exists()
action = 'update' if existing else 'create'
headers_flag = '--update-headers' if existing else '--headers'
argv = ['scheduler', 'jobs', action, 'http', job, '--project', project, '--location', region,
        '--schedule', schedule, '--time-zone', 'Asia/Tokyo',
        '--uri', service['status']['url'] + path, '--http-method', 'POST',
        headers_flag, 'X-Storage-Cleanup-Secret=' + secret, '--attempt-deadline', '180s', '--quiet']
if mode == 'cleanup':
    argv += retry
if subprocess.run(['gcloud', *argv], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode:
    raise SystemExit("Scheduler の更新に失敗しました")
print(f'{job}: {schedule} (Asia/Tokyo), secret source: {source}')
PY
