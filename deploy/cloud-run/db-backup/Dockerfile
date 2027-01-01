# Cloud Run Job track-talk-db-backup。backup.py の説明と更新手順は docs/cloud-run-deploy.md を参照。
FROM postgres:17.12-bookworm@sha256:b05ed042e6779f57c6a9b67eb475035c254a7ac8b6dfb1280491aa5bd83da3b8
RUN apt-get update && apt-get install -y --no-install-recommends python3 ca-certificates && rm -rf /var/lib/apt/lists/*
WORKDIR /app
COPY backup.py /app/backup.py
RUN chmod 0444 /app/backup.py
USER postgres
ENTRYPOINT ["/usr/bin/python3", "/app/backup.py"]
