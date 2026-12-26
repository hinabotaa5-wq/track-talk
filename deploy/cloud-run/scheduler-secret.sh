# 呼び出し元の SECRET に Scheduler 用の値を設定する。値はログに出さない。
load_scheduler_secret() {
  local name=$1
  SECRET=$(python3 - "$PROJECT_ID" "$REGION" "$API" "$name" <<'PY'
import json
import subprocess
import sys

project, region, api, name = sys.argv[1:]


def read(*args):
    result = subprocess.run(["gcloud", *args, "--project", project],
                            stdout=subprocess.PIPE, text=True, check=True)
    return result.stdout


service = json.loads(read("run", "services", "describe", api, "--region", region, "--format=json"))
container = service["spec"]["template"]["spec"]["containers"][0]
item = next((v for v in container.get("env", []) if v["name"] == name), None)
if item is None:
    sys.exit(0)
if "valueFrom" in item:
    ref = item["valueFrom"]["secretKeyRef"]
    value = read("secrets", "versions", "access", ref.get("key") or "latest",
                 "--secret", ref["name"]).rstrip("\n")
else:
    value = item.get("value")
if not value or not value.strip():
    sys.exit("既存の設定から値を取得できません。更新を中止します。")
sys.stdout.write(value)
PY
  )
  # 初回の未設定時だけ従来どおり作成。参照の読み取り失敗時は set -e で停止する。
  if [[ -z "$SECRET" ]]; then
    SECRET=$(openssl rand -hex 32)
    gcloud run services update "$API" --project "$PROJECT_ID" --region "$REGION" \
      --update-env-vars "$name=$SECRET" --quiet
  fi
}
