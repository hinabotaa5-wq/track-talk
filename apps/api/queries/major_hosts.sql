-- name: ListUpcomingMajorHosts :many
SELECT kind, year, name, city, country, venue, starts_on, ends_on, schedule_label, image_url, page_url,
       image_author, image_license, image_license_url, image_source_url, image_title
FROM major_hosts
WHERE ends_on >= sqlc.arg(today)::date
ORDER BY starts_on ASC, name ASC;

-- name: DeleteMajorHostsNotInYears :exec
-- 今回の取り込みになかった年の行だけ消す（ある年の行は UpsertMajorHost で更新する）。
DELETE FROM major_hosts
WHERE kind = sqlc.arg(kind)
  AND year <> ALL (sqlc.arg(years)::int[]);

-- name: UpsertMajorHost :exec
-- 写真の URL と表示情報（作者・ライセンス・出典・タイトル、#1553）は常に組で扱う。
-- 新しい写真が取れたら組ごと置き換え、取れず同じ開催地なら前回の組を残し、開催地が変われば組ごと空にする。
INSERT INTO major_hosts (
    kind, year, name, city, country, venue, starts_on, ends_on, schedule_label, image_url, page_url,
    image_author, image_license, image_license_url, image_source_url, image_title
) VALUES (
    sqlc.arg(kind), sqlc.arg(year), sqlc.arg(name), sqlc.arg(city), sqlc.arg(country), sqlc.arg(venue),
    sqlc.arg(starts_on), sqlc.arg(ends_on), sqlc.arg(schedule_label), sqlc.arg(image_url), sqlc.arg(page_url),
    sqlc.arg(image_author), sqlc.arg(image_license), sqlc.arg(image_license_url), sqlc.arg(image_source_url), sqlc.arg(image_title)
)
ON CONFLICT (kind, year) DO UPDATE
SET name = EXCLUDED.name,
    city = EXCLUDED.city,
    country = EXCLUDED.country,
    venue = EXCLUDED.venue,
    starts_on = EXCLUDED.starts_on,
    ends_on = EXCLUDED.ends_on,
    schedule_label = EXCLUDED.schedule_label,
    -- 写真が取れなかったとき（Wikimedia の一時的な失敗など）は、同じ開催地の前回の写真を表示情報ごと残す。
    image_url = CASE
        WHEN EXCLUDED.image_url <> '' THEN EXCLUDED.image_url
        WHEN major_hosts.city = EXCLUDED.city THEN major_hosts.image_url
        ELSE ''
    END,
    image_author = CASE
        WHEN EXCLUDED.image_url <> '' THEN EXCLUDED.image_author
        WHEN major_hosts.city = EXCLUDED.city THEN major_hosts.image_author
        ELSE ''
    END,
    image_license = CASE
        WHEN EXCLUDED.image_url <> '' THEN EXCLUDED.image_license
        WHEN major_hosts.city = EXCLUDED.city THEN major_hosts.image_license
        ELSE ''
    END,
    image_license_url = CASE
        WHEN EXCLUDED.image_url <> '' THEN EXCLUDED.image_license_url
        WHEN major_hosts.city = EXCLUDED.city THEN major_hosts.image_license_url
        ELSE ''
    END,
    image_source_url = CASE
        WHEN EXCLUDED.image_url <> '' THEN EXCLUDED.image_source_url
        WHEN major_hosts.city = EXCLUDED.city THEN major_hosts.image_source_url
        ELSE ''
    END,
    image_title = CASE
        WHEN EXCLUDED.image_url <> '' THEN EXCLUDED.image_title
        WHEN major_hosts.city = EXCLUDED.city THEN major_hosts.image_title
        ELSE ''
    END,
    page_url = EXCLUDED.page_url,
    updated_at = now();
