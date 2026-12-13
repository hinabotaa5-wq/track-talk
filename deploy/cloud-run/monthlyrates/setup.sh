#!/usr/bin/env bash
# Operator setup for the monthly display-pricing jobs. Run only when provisioning is authorized.
set -euo pipefail

: "${PROJECT_ID:?Set the target Google Cloud project}"
: "${IMAGE:?Set the versioned API image containing /app/monthlyrates}"
: "${JOB_SERVICE_ACCOUNT:?Set the Cloud Run job service account}"
: "${SCHEDULER_SERVICE_ACCOUNT:?Set the Cloud Scheduler invoker service account}"
: "${DATABASE_SECRET_REF:?Set the database secret reference in NAME:VERSION format}"

region=asia-northeast1

setup_job() {
  local name=$1 args=$2 schedule=$3
  local action=create
  if gcloud run jobs describe "$name" --project "$PROJECT_ID" --region "$region" >/dev/null 2>&1; then
    action=update
  fi
  local job_args=(--project "$PROJECT_ID" --region "$region"
    --image "$IMAGE" --command /app/monthlyrates
    --set-secrets "DATABASE_URL=$DATABASE_SECRET_REF" --service-account "$JOB_SERVICE_ACCOUNT"
    --tasks 1 --max-retries 0 --task-timeout 120s --quiet)
  if [ -n "$args" ]; then
    job_args+=(--args="$args")
  fi
  gcloud run jobs "$action" "$name" "${job_args[@]}"
  # The scheduler identity may only start this job; it gets no data access.
  gcloud run jobs add-iam-policy-binding "$name" --project "$PROJECT_ID" --region "$region" \
    --member "serviceAccount:$SCHEDULER_SERVICE_ACCOUNT" --role roles/run.invoker --quiet >/dev/null

  local uri="https://run.googleapis.com/v2/projects/$PROJECT_ID/locations/$region/jobs/$name:run"
  local schedule_args=(--project "$PROJECT_ID" --location "$region" --schedule "$schedule"
    --time-zone Asia/Tokyo --uri "$uri" --http-method POST
    --oauth-service-account-email "$SCHEDULER_SERVICE_ACCOUNT" --attempt-deadline 180s --quiet)
  if gcloud scheduler jobs describe "$name" --project "$PROJECT_ID" --location "$region" >/dev/null 2>&1; then
    gcloud scheduler jobs update http "$name" "${schedule_args[@]}"
  else
    gcloud scheduler jobs create http "$name" "${schedule_args[@]}"
    gcloud scheduler jobs pause "$name" --project "$PROJECT_ID" --location "$region" --quiet
  fi
}

setup_job track-talk-monthlyrates "" '0 8 1 * *'
setup_job track-talk-monthlyrates-verify '-verify-month' '0 12 1 * *'
