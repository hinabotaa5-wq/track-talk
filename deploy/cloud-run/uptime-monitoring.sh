#!/usr/bin/env bash
# Web と API の死活監視を、Cloud Monitoring の稼働時間チェック（Uptime check）と通知ポリシーで作る／更新する。
# 確認は Google の監視拠点（アジア太平洋・米国・欧州）から外向きに行い、API と同じリージョンの中では動かない。
# GitHub のトークンや新しい秘密の値は使わない。通知はメール（Cloud Monitoring の通知チャンネル）。
#
# Cloud Shell で流す。何度流しても同じ設定に揃える（既存のチェック・ポリシーは表示名で探して更新する）。
#   PROJECT_ID=<プロジェクトID> ALERT_EMAIL=<通知先メール> bash deploy/cloud-run/uptime-monitoring.sh
# 既存の通知チャンネルを使うときは ALERT_EMAIL の代わりに
#   NOTIFICATION_CHANNEL=projects/<プロジェクトID>/notificationChannels/<ID>
# を渡す（gcloud beta monitoring channels list で確かめられる）。
set -euo pipefail

: "${PROJECT_ID:?PROJECT_ID を指定してください}"
if [ -z "${ALERT_EMAIL:-}" ] && [ -z "${NOTIFICATION_CHANNEL:-}" ]; then
  echo "ALERT_EMAIL か NOTIFICATION_CHANNEL を指定してください" >&2
  exit 1
fi
REGION=asia-northeast1
API=track-talk-api
WEB_HOST=track-talk.netlify.app
# Web は / が /coaching への 307 を返す。稼働時間チェックは転送をたどらないので、転送先を直接見る。
WEB_PATH=/coaching
POLICY_NAME="TrackTalk 死活監視"
MONITORING=https://monitoring.googleapis.com/v3/projects/$PROJECT_ID

gcloud config set project "$PROJECT_ID"
gcloud services enable monitoring.googleapis.com

API_URL=$(gcloud run services describe "$API" --region "$REGION" --format='value(status.url)')
API_HOST=${API_URL#https://}
API_HOST=${API_HOST%/}
if [ -z "$API_HOST" ]; then
  echo "API の URL を取得できませんでした" >&2
  exit 1
fi

api() {
  # Cloud Monitoring の REST API を呼ぶ。応答本文は呼び出し側で必要な値だけを取り出す。
  local method=$1 url=$2 body=${3:-}
  local args=(--silent --show-error --fail-with-body -X "$method" "$url"
    -H "Authorization: Bearer $(gcloud auth print-access-token)" -H "Content-Type: application/json")
  if [ -n "$body" ]; then
    args+=(--data "$body")
  fi
  curl "${args[@]}"
}

uptime_check() {
  # 表示名・ホスト・パスで1つのチェックを作るか更新する。15分ごと・3拠点・タイムアウト12秒・200 のみ合格。
  local name=$1 host=$2 path=$3
  local id
  id=$(gcloud monitoring uptime list-configs --filter="displayName=\"$name\"" --format='value(name)' | head -n1)
  local regions=asia-pacific,usa-oregon,europe
  if [ -n "$id" ]; then
    gcloud monitoring uptime update "${id##*/}" --path="$path" --validate-ssl=true --period=15 --timeout=12 \
      --set-regions="$regions" --set-status-codes=200 --quiet >/dev/null
    echo "稼働時間チェック「$name」を更新しました。"
  else
    gcloud monitoring uptime create "$name" --resource-type=uptime-url \
      --resource-labels="host=$host,project_id=$PROJECT_ID" \
      --protocol=https --port=443 --path="$path" --validate-ssl=true --period=15 --timeout=12 \
      --regions="$regions" --status-codes=200 --quiet >/dev/null
    echo "稼働時間チェック「$name」を作成しました。"
  fi
}

echo "== 稼働時間チェック"
uptime_check "TrackTalk Web" "$WEB_HOST" "$WEB_PATH"
uptime_check "TrackTalk API" "$API_HOST" "/health"

echo "== 通知チャンネル"
CHANNEL=${NOTIFICATION_CHANNEL:-}
if [ -z "$CHANNEL" ]; then
  CHANNEL=$(api GET "$MONITORING/notificationChannels?filter=$(python3 -c 'import sys,urllib.parse;print(urllib.parse.quote(sys.argv[1]))' "type=\"email\" AND labels.email_address=\"$ALERT_EMAIL\"")" |
    python3 -c 'import json,sys;c=json.load(sys.stdin).get("notificationChannels",[]);print(c[0]["name"] if c else "")')
  if [ -z "$CHANNEL" ]; then
    CHANNEL=$(api POST "$MONITORING/notificationChannels" "$(python3 -c 'import json,sys;print(json.dumps({"type":"email","displayName":"TrackTalk 死活監視","labels":{"email_address":sys.argv[1]}}))' "$ALERT_EMAIL")" |
      python3 -c 'import json,sys;print(json.load(sys.stdin)["name"])')
    echo "メールの通知チャンネルを作成しました。"
  else
    echo "既存のメール通知チャンネルを使います。"
  fi
fi

echo "== 通知ポリシー"
# 3拠点のうち2拠点以上が続けて失敗したら、対象（ホスト）ごとに障害として通知し、戻れば復旧を通知する。
# 1拠点だけの失敗は、その拠点側の経路の不調として扱い通知しない。
POLICY=$(python3 - "$POLICY_NAME" "$CHANNEL" "$WEB_HOST" "$API_HOST" <<'PY'
import json, sys
name, channel, web, api = sys.argv[1:5]
print(json.dumps({
    "displayName": name,
    "combiner": "OR",
    "enabled": True,
    "notificationChannels": [channel],
    "documentation": {
        "mimeType": "text/markdown",
        "content": "TrackTalk の Web または API が、2拠点以上から続けて応答しません。docs/uptime.md の「初動と再開」を見てください。",
    },
    "alertStrategy": {"autoClose": "1800s", "notificationPrompts": ["OPENED", "CLOSED"]},
    "conditions": [{
        "displayName": "死活監視: 2拠点以上で失敗",
        "conditionThreshold": {
            "filter": ('metric.type="monitoring.googleapis.com/uptime_check/check_passed" AND resource.type="uptime_url" '
                       f'AND resource.label.host=one_of("{web}","{api}")'),
            "aggregations": [{
                "alignmentPeriod": "1200s",
                "perSeriesAligner": "ALIGN_NEXT_OLDER",
                "crossSeriesReducer": "REDUCE_COUNT_FALSE",
                "groupByFields": ["resource.label.host"],
            }],
            "comparison": "COMPARISON_GT",
            "thresholdValue": 1,
            "duration": "0s",
            "trigger": {"count": 1},
        },
    }],
}, ensure_ascii=False))
PY
)
EXISTING=$(api GET "$MONITORING/alertPolicies?filter=$(python3 -c 'import sys,urllib.parse;print(urllib.parse.quote(sys.argv[1]))' "display_name=\"$POLICY_NAME\"")" |
  python3 -c 'import json,sys;p=json.load(sys.stdin).get("alertPolicies",[]);print(p[0]["name"] if p else "")')
if [ -n "$EXISTING" ]; then
  api PATCH "https://monitoring.googleapis.com/v3/$EXISTING" "$POLICY" >/dev/null
  echo "通知ポリシー「$POLICY_NAME」を更新しました。"
else
  api POST "$MONITORING/alertPolicies" "$POLICY" >/dev/null
  echo "通知ポリシー「$POLICY_NAME」を作成しました。"
fi

echo "完了しました。Cloud Console → Monitoring → Uptime checks で、2つのチェックが緑になることを確かめてください。"
echo "止めるときは、Monitoring → Alerting で「$POLICY_NAME」を無効にする（チェックは残る）。"
