# 呼び出し元の SECRET に Scheduler 用の値を設定する。値はログに出さない。
load_scheduler_secret() {
  local name=$1
  SECRET=$(python3 - "$PROJECT_ID" "$REGION" "$API" "$name" <<'PY'
import json
import secrets
import subprocess
import sys

project, region, api, name = sys.argv[1:]


def run(*args, data=None):
    result = subprocess.run(["gcloud", *args, "--project", project],
                            input=data, stdout=subprocess.PIPE, text=True, check=True)
    return result.stdout


def provision(spec):
    secret = api + "-" + name.lower().replace("_", "-")
    account = spec.get("serviceAccountName")
    if not account:
        sys.exit("Cloud Run の実行サービスアカウントを明示してから再実行してください。")
    value = secrets.token_hex(32)
    # 値は標準入力だけで渡す。同名の秘密があっても勝手に版を追加しない。
    run("secrets", "create", secret, "--replication-policy=automatic", "--data-file=-",
        "--quiet", data=value)
    run("secrets", "add-iam-policy-binding", secret, "--member=serviceAccount:" + account,
        "--role=roles/secretmanager.secretAccessor", "--quiet")
    # --set-secrets は他の参照も置換するため、既存の参照・マウントがあれば差分更新。
    configured = any("secretKeyRef" in env.get("valueFrom", {})
                     for c in spec["containers"] for env in c.get("env", []))
    mounted = any("secret" in v for v in spec.get("volumes", []))
    flag = "--update-secrets" if configured or mounted else "--set-secrets"
    run("run", "services", "update", api, "--region", region, flag,
        f"{name}={secret}:1", "--quiet")
    return value


try:
    service = json.loads(run("run", "services", "describe", api, "--region", region, "--format=json"))
    spec = service["spec"]["template"]["spec"]
    item = next((v for v in spec["containers"][0].get("env", []) if v["name"] == name), None)
    if item is None:
        value = provision(spec)
    elif "valueFrom" in item:
        ref = item["valueFrom"]["secretKeyRef"]
        value = run("secrets", "versions", "access", ref.get("key") or "latest",
                    "--secret", ref["name"]).rstrip("\n")
    else:
        value = item.get("value")
except (subprocess.CalledProcessError, KeyError, ValueError):
    sys.exit(f"{name} の設定を中止しました。Secret Manager API と作成・参照・IAM 権限を確認し、"
             "作成済みなら実行サービスアカウントに secretAccessor を付与し、"
             "Cloud Run に --update-secrets で参照を設定してから再実行してください。")
if not value or not value.strip():
    sys.exit("既存の設定から値を取得できません。更新を中止します。")
sys.stdout.write(value)
PY
  ) || return 1
}
