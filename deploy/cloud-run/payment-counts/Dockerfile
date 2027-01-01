# Cloud Run Job track-talk-payment-counts。counts.py の説明と実行手順は docs/cloud-run-deploy.md を参照。
FROM postgres:17.12-bookworm@sha256:b05ed042e6779f57c6a9b67eb475035c254a7ac8b6dfb1280491aa5bd83da3b8
RUN apt-get update && apt-get install -y --no-install-recommends python3 ca-certificates && rm -rf /var/lib/apt/lists/*
WORKDIR /app
COPY counts.py /app/counts.py
# 想定するDB版。apps/api/migrations の最大番号を scripts/latest-migration.sh で出して --build-arg で渡す（本体 #1977）。
# 渡し忘れ・数字以外はビルド自体を失敗させ、版不明のイメージを作らない。
ARG EXPECTED_MIGRATION
RUN case "$EXPECTED_MIGRATION" in ''|0*|*[!0-9]*) echo "EXPECTED_MIGRATION を --build-arg EXPECTED_MIGRATION=\$(bash scripts/latest-migration.sh) で渡してください" >&2; exit 1;; esac \
 && printf '%s\n' "$EXPECTED_MIGRATION" > /app/expected_migration \
 && chmod 0444 /app/counts.py /app/expected_migration
USER postgres
ENTRYPOINT ["/usr/bin/python3", "/app/counts.py"]
