-- name: Settings :one
SELECT * FROM config WHERE id=1;

-- name: Configure :exec
UPDATE config SET retention=?, record_interval_seconds=?, record_on_change=?, max_interval_seconds=?,
    temperature_change=?, humidity_change=?, pressure_change=?, acceleration_change=?,
    stale=?, inactive_hours=?, archive_days=?, site=?, model=?, effort=?,
    auto_save_analyses=?, analysis_retention=? WHERE id=1;

-- name: Recording :one
SELECT record_interval_seconds, record_on_change, max_interval_seconds,
    temperature_change, humidity_change, pressure_change, acceleration_change
FROM config WHERE id=1;

-- name: AcceptGateway :execrows
INSERT INTO gateways(mac, last_post, last_authorization)
SELECT sqlc.arg(mac), sqlc.arg(last_post), sqlc.arg(last_authorization)
WHERE NOT EXISTS (SELECT 1 FROM gateways)
   OR EXISTS (SELECT 1 FROM gateways WHERE mac=sqlc.arg(mac))
ON CONFLICT(mac) DO UPDATE SET
    last_post=excluded.last_post,
    last_authorization=excluded.last_authorization;

-- name: Gateways :many
SELECT mac, last_post, last_authorization FROM gateways ORDER BY mac;

-- name: AddGateway :exec
INSERT INTO gateways(mac) VALUES(?) ON CONFLICT(mac) DO NOTHING;

-- name: DeleteGateway :exec
DELETE FROM gateways WHERE mac=?;

-- name: Register :exec
INSERT INTO sensors(mac,position) VALUES(?,(SELECT COALESCE(MAX(position),-1)+1 FROM sensors))
ON CONFLICT(mac) DO NOTHING;

-- name: Record :execrows
INSERT INTO readings(mac, stamp, measured, received, temperature, humidity, pressure, accel_x, accel_y, accel_z, tag_id, provisional)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(mac,stamp) DO NOTHING;

-- name: PreviousSample :one
SELECT * FROM readings WHERE mac=? AND measured<=? AND NOT provisional
ORDER BY measured DESC,id DESC LIMIT 1;

-- name: NextSample :one
SELECT * FROM readings WHERE mac=? AND measured>? AND NOT provisional
ORDER BY measured,id LIMIT 1;

-- name: NearbySample :one
SELECT EXISTS (
    SELECT 1 FROM readings
    WHERE mac=? AND measured > sqlc.arg(lower_bound) AND measured < sqlc.arg(upper_bound)
      AND NOT provisional
);

-- name: RemoveProvisional :exec
DELETE FROM readings WHERE id=? AND provisional;

-- name: EditSensor :execrows
UPDATE sensors SET name=?, position=?, hidden=?, pinned=?,
    location_type=?, description=?, temp_min=?, temp_max=?,
    humidity_min=?, humidity_max=?, movement_expected=? WHERE mac=?;

-- name: GetSensor :one
SELECT * FROM sensors WHERE mac=?;

-- name: Sensors :many
SELECT * FROM sensors ORDER BY position,mac;

-- name: Latest :one
SELECT * FROM readings WHERE mac=? ORDER BY measured DESC,id DESC LIMIT 1;

-- name: Prune :execrows
DELETE FROM readings WHERE measured < ?;

-- name: Preview :one
SELECT count(*) FROM readings WHERE measured < ?;

-- name: Diagnostics :one
SELECT CAST(COALESCE(sum(samples),0) AS INTEGER) AS samples,
       CAST(COALESCE((SELECT MIN(measured) FROM readings),0) AS INTEGER) AS oldest
FROM sensor_activity;

-- name: Activity :many
SELECT * FROM sensor_activity ORDER BY mac;

-- name: ForgetSensor :execrows
DELETE FROM sensors WHERE mac=? AND NOT EXISTS (SELECT 1 FROM readings WHERE readings.mac=sensors.mac);

-- name: GatewaySnapshot :many
SELECT s.mac, CAST(COALESCE(r.tag_id,s.mac) AS TEXT) AS tag_id,
       r.temperature, r.humidity, r.pressure
FROM sensors s JOIN readings r ON r.id=(
    SELECT id FROM readings WHERE mac=s.mac ORDER BY measured DESC,id DESC LIMIT 1
)
WHERE NOT s.hidden;

-- name: InsertAnalysisReport :exec
INSERT INTO analysis_reports(
    id, created_at, focus_start, focus_end, baseline_json, timezone, objective, question, window_key,
    model, reasoning_effort, prompt_version, schema_version, stats_version,
    report_json, coverage_json, visualizations_json, evidence_json, request_id,
    noteworthy_count, unusual_count, positive_count, sensor_count
) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?);

-- name: InsertAnalysisReportSensor :exec
INSERT INTO analysis_report_sensors(report_id, mac, sensor_label) VALUES(?,?,?);

-- name: InvalidateReportsForSensor :exec
UPDATE analysis_reports SET invalidated = TRUE
WHERE id IN (SELECT report_id FROM analysis_report_sensors WHERE mac = ?);

-- name: DeleteAnalysisReport :execrows
DELETE FROM analysis_reports WHERE id = ?;

-- name: PruneAnalysisReports :execrows
DELETE FROM analysis_reports WHERE created_at < ?;

-- name: PreviewPruneAnalysisReports :one
SELECT count(*) FROM analysis_reports WHERE created_at < ?;

-- name: GetAnalysisReportByRequestID :one
SELECT * FROM analysis_reports WHERE request_id = ?;

-- name: VisibleAnalysisReportCount :one
SELECT count(*) FROM analysis_reports r
WHERE NOT r.invalidated
  AND NOT EXISTS (
      SELECT 1 FROM analysis_report_sensors ars
      LEFT JOIN sensors s ON s.mac = ars.mac
      WHERE ars.report_id = r.id AND (s.mac IS NULL OR s.hidden)
  );
