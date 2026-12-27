-- name: Settings :one
SELECT * FROM config WHERE id=1;

-- name: Configure :exec
UPDATE config SET retention=?, record_interval_seconds=?, record_on_change=?, max_interval_seconds=?,
    temperature_change=?, humidity_change=?, pressure_change=?, acceleration_change=?,
    stale=?, inactive_days=?, hide_inactive=?, site=?, model=?, effort=?,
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
SELECT id, mac, name, site, last_post, last_authorization FROM gateways ORDER BY id;

-- name: PublicGateway :one
SELECT g.* FROM gateways g
WHERE (g.id=sqlc.arg(gateway_id) OR sqlc.arg(gateway_id)=0)
  AND EXISTS (SELECT 1 FROM sensors s WHERE s.gateway=g.mac AND NOT s.hidden)
ORDER BY g.id LIMIT 1;

-- name: GatewayByID :one
SELECT id, mac, name, site, last_post, last_authorization FROM gateways WHERE id=?;

-- name: GatewayByMac :one
SELECT id, mac, name, site, last_post, last_authorization FROM gateways WHERE mac=?;

-- name: AddGateway :exec
INSERT INTO gateways(mac) VALUES(?) ON CONFLICT(mac) DO NOTHING;

-- name: NameGateway :exec
UPDATE gateways SET name=? WHERE mac=?;

-- name: SetGatewaySite :exec
UPDATE gateways SET site=? WHERE mac=?;

-- name: ClearConfigSite :exec
UPDATE config SET site='' WHERE id=1;

-- name: DeleteGateway :exec
DELETE FROM gateways WHERE mac=?;

-- name: DeleteGatewayReports :exec
DELETE FROM analysis_reports WHERE analysis_reports.gateway=sqlc.arg(gateway) OR analysis_reports.id IN (
    SELECT ars.report_id FROM analysis_report_sensors ars
    JOIN sensors s ON s.mac=ars.mac WHERE s.gateway=sqlc.arg(gateway)
);

-- name: DeleteGatewayReadings :exec
DELETE FROM readings WHERE mac IN (SELECT mac FROM sensors WHERE gateway=?);

-- name: DeleteGatewaySensors :exec
DELETE FROM sensors WHERE gateway=?;

-- name: GatewaysWithEnergyData :many
SELECT gateway FROM meter_imports
UNION
SELECT gateway FROM energy_models WHERE kind='fit'
UNION
SELECT gateway FROM energy_config WHERE enabled;

-- name: EnsureGatewayEnergyConfig :exec
INSERT OR IGNORE INTO energy_config(gateway) VALUES(?);

-- name: AreaPriceSource :one
SELECT price_source FROM price_feeds WHERE area=?;

-- name: SetAreaPriceSource :execrows
UPDATE price_feeds SET price_source=sqlc.arg(price_source)
WHERE area=sqlc.arg(area) AND price_source!=sqlc.arg(price_source);

-- name: EnabledPriceFeeds :many
SELECT * FROM price_feeds WHERE area IN (SELECT area FROM energy_config WHERE enabled AND fixed_price_c IS NULL);

-- name: AdoptEnergyConfig :exec
UPDATE energy_config SET gateway=?1
WHERE gateway='' AND NOT EXISTS (SELECT 1 FROM energy_config WHERE gateway=?1);

-- name: AdoptWeatherForecast :exec
UPDATE weather_forecast SET gateway=?1
WHERE gateway='' AND NOT EXISTS (SELECT 1 FROM weather_forecast WHERE gateway=?1);

-- name: AdoptMeterImports :exec
UPDATE meter_imports SET gateway=?1
WHERE gateway='' AND NOT EXISTS (SELECT 1 FROM meter_imports WHERE gateway=?1);

-- name: AdoptMeterReadings :exec
UPDATE meter_readings SET gateway=?1
WHERE gateway='' AND NOT EXISTS (SELECT 1 FROM meter_readings WHERE gateway=?1);

-- name: AdoptEnergyModels :exec
UPDATE energy_models SET gateway=?1
WHERE gateway='' AND NOT EXISTS (SELECT 1 FROM energy_models WHERE gateway=?1);

-- name: DeleteGatewayForecast :exec
DELETE FROM weather_forecast WHERE gateway=?;

-- name: DeleteGatewayMeterReadings :exec
DELETE FROM meter_readings WHERE gateway=?;

-- name: DeleteGatewayMeterImports :exec
DELETE FROM meter_imports WHERE gateway=?;

-- name: DeleteGatewayEnergyModels :exec
DELETE FROM energy_models WHERE gateway=?;

-- name: DeleteGatewayEnergyConfig :exec
DELETE FROM energy_config WHERE gateway=?;

-- name: Register :exec
INSERT INTO sensors(mac,position) VALUES(?,(SELECT COALESCE(MAX(position),-1)+1 FROM sensors))
ON CONFLICT(mac) DO NOTHING;

-- name: AssignGateway :exec
-- A sensor heard by several gateways stays with one until that one goes quiet.
-- Moving from one gateway to another clears any saved automatic pick.
UPDATE sensors
SET pick=CASE WHEN sensors.gateway!='' AND sensors.gateway!=sqlc.arg(gateway) THEN '' ELSE sensors.pick END,
    ownership=CASE WHEN sensors.gateway!=sqlc.arg(gateway) THEN hex(randomblob(16)) ELSE sensors.ownership END,
    hidden=CASE WHEN sensors.gateway=''
        THEN COALESCE((SELECT hidden_before FROM quarantined_sensors q WHERE q.mac=sensors.mac), sensors.hidden)
        ELSE sensors.hidden END,
    gateway=sqlc.arg(gateway),
    gateway_seen=sqlc.arg(now)
WHERE sensors.mac=sqlc.arg(mac) AND (
    sensors.gateway=sqlc.arg(gateway)
    OR sensors.gateway_seen < sqlc.arg(now) - (SELECT max(stale, 600) FROM config)
    OR NOT EXISTS (SELECT 1 FROM gateways WHERE gateways.mac=sensors.gateway)
);

-- name: ReleaseQuarantinedSensor :execrows
DELETE FROM quarantined_sensors WHERE quarantined_sensors.mac=sqlc.arg(mac)
AND EXISTS (SELECT 1 FROM sensors WHERE sensors.mac=sqlc.arg(mac) AND sensors.gateway=sqlc.arg(gateway));

-- name: ClearQuarantinedSensor :exec
DELETE FROM quarantined_sensors WHERE mac=?;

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
UPDATE sensors SET name=?, position=?, hidden=?, pinned=?, pick=?,
    description=?, temp_min=?, temp_max=?,
    humidity_min=?, humidity_max=?, movement_expected=? WHERE mac=?;

-- name: GetSensor :one
SELECT * FROM sensors WHERE mac=?;

-- name: Sensors :many
SELECT * FROM sensors ORDER BY position,mac;

-- name: SensorsByGateway :many
SELECT * FROM sensors WHERE gateway=? ORDER BY position,mac;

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
SELECT a.mac, a.first, a.last, a.samples, s.gateway
FROM sensor_activity a JOIN sensors s ON s.mac=a.mac ORDER BY a.mac;

-- name: ForgetSensor :execrows
DELETE FROM sensors WHERE mac=? AND NOT EXISTS (SELECT 1 FROM readings WHERE readings.mac=sensors.mac);

-- name: GatewaySnapshot :many
SELECT s.mac, CAST(COALESCE(r.tag_id,s.mac) AS TEXT) AS tag_id,
       r.temperature, r.humidity, r.pressure
FROM sensors s JOIN readings r ON r.id=(
    SELECT id FROM readings WHERE mac=s.mac ORDER BY measured DESC,id DESC LIMIT 1
)
WHERE NOT s.hidden AND s.gateway IN (SELECT mac FROM gateways);

-- name: InsertAnalysisReport :exec
INSERT INTO analysis_reports(
    id, gateway, created_at, focus_start, focus_end, baseline_json, timezone, objective, question, window_key,
    model, reasoning_effort, prompt_version, schema_version, stats_version,
    report_json, coverage_json, visualizations_json, evidence_json, request_id,
    noteworthy_count, unusual_count, positive_count, sensor_count
) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?);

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

-- name: VisibleAnalysisReportCount :one
SELECT count(*) FROM analysis_reports r
WHERE NOT r.invalidated
  AND NOT EXISTS (
      SELECT 1 FROM analysis_report_sensors ars
      LEFT JOIN sensors s ON s.mac = ars.mac
      WHERE ars.report_id = r.id AND (s.mac IS NULL OR s.hidden)
  );

-- name: SetPick :execrows
UPDATE sensors SET pick=? WHERE mac=? AND name=? AND ownership=? AND NOT hidden;

-- name: EnergyConfig :one
SELECT * FROM energy_config WHERE gateway = ?;

-- name: AllEnergyConfigs :many
SELECT * FROM energy_config ORDER BY gateway;

-- name: SaveEnergyConfig :exec
UPDATE energy_config SET enabled=?, public_visible=?, area=?, fixed_price_c=?, forecast_source=?,
    latitude=?, longitude=?, vat_percent=?, margin_c=?, transfer_day_c=?, transfer_night_c=?,
    tax_c=?, comfort_floor=?, frost_floor=?, max_heat_kw=?,
    occupied_temp_c=?, unoccupied_temp_c=?, forecast_occupancy=?,
    manual_targets=?, planned_stays=?, station_id=?, resolved_station=?,
    outdoor_sensor=?, indoor_sensors=? WHERE gateway = ?;

-- name: SetChosenSensors :exec
UPDATE energy_config SET outdoor_sensor=?, indoor_sensors=? WHERE gateway = ?;

-- name: SetResolvedStation :execrows
UPDATE energy_config SET resolved_station=?
WHERE gateway=? AND enabled AND forecast_source='fmi' AND latitude=? AND longitude=? AND station_id IS NULL;

-- name: SaveObservation :execrows
INSERT INTO weather_observations(station, start, temperature) VALUES(?, ?, ?)
ON CONFLICT(station, start) DO UPDATE SET temperature=excluded.temperature
WHERE temperature IS NOT excluded.temperature;

-- name: StationHours :many
SELECT * FROM weather_observations WHERE station=? AND start>=? AND start<? ORDER BY start;

-- name: UpsertSpotPrice :exec
INSERT INTO spot_prices(area, start, "end", eur_mwh, source, fetched)
VALUES(?, ?, ?, ?, ?, ?)
ON CONFLICT(area, start) DO UPDATE SET
    "end" = excluded."end",
    eur_mwh = excluded.eur_mwh,
    source = excluded.source,
    fetched = excluded.fetched;

-- name: SpotPricesRange :many
SELECT area, start, "end", eur_mwh, source, fetched
FROM spot_prices
WHERE area = ? AND "end" > ? AND start < ?
ORDER BY start;

-- name: LatestSpotPriceEnd :one
SELECT CAST(COALESCE(MAX("end"), 0) AS INTEGER) AS latest_end FROM spot_prices WHERE area = ?;

-- name: SpotPriceStats :one
SELECT CAST(count(*) AS INTEGER) AS count,
       CAST(COALESCE(MIN(start), 0) AS INTEGER) AS first_ts,
       CAST(COALESCE(MAX("end"), 0) AS INTEGER) AS last_ts,
       CAST(COALESCE(MAX(fetched), 0) AS INTEGER) AS fetched
FROM spot_prices WHERE area = ?;

-- name: ClearForecast :exec
DELETE FROM weather_forecast WHERE gateway = ?;

-- name: InsertForecast :exec
INSERT INTO weather_forecast(gateway, start, temperature, wind, issued, source)
VALUES(?, ?, ?, ?, ?, ?)
ON CONFLICT(gateway, start) DO UPDATE SET
    temperature = excluded.temperature,
    wind = excluded.wind,
    issued = excluded.issued,
    source = excluded.source;

-- name: ForecastRange :many
SELECT gateway, start, temperature, wind, issued, source
FROM weather_forecast
WHERE gateway = ? AND start >= ? AND start <= ?
ORDER BY start;

-- name: ForecastIssued :one
SELECT CAST(COALESCE(MAX(issued), 0) AS INTEGER) FROM weather_forecast WHERE gateway = ?;

-- name: MeterImportByHash :one
SELECT * FROM meter_imports WHERE gateway = ? AND sha256 = ?;

-- name: InsertMeterImport :one
INSERT INTO meter_imports(gateway, sha256, filename, imported, rows, first, last)
VALUES(?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: MeterImports :many
SELECT id, filename, imported, rows, first AS first_ts, last AS last_ts
FROM meter_imports
WHERE gateway = ?
ORDER BY imported DESC, id DESC;

-- name: UpsertMeterReading :exec
INSERT INTO meter_readings(gateway, start, "end", kwh, spot_c, import_id)
VALUES(?, ?, ?, ?, ?, ?)
ON CONFLICT(gateway, start) DO UPDATE SET
    "end" = excluded."end",
    kwh = excluded.kwh,
    spot_c = excluded.spot_c,
    import_id = excluded.import_id;

-- name: MeterReadingsRange :many
SELECT gateway, start, "end", kwh, spot_c, import_id
FROM meter_readings
WHERE gateway = ? AND start >= ? AND start < ?
ORDER BY start;

-- name: AllMeterReadings :many
SELECT gateway, start, "end", kwh, spot_c, import_id
FROM meter_readings
WHERE gateway = ?
ORDER BY start;

-- name: MeterReadingsStats :one
SELECT CAST(count(*) AS INTEGER) AS count,
       CAST(COALESCE(MIN(start), 0) AS INTEGER) AS first_ts,
       CAST(COALESCE(MAX("end"), 0) AS INTEGER) AS last_ts,
       CAST(COALESCE(SUM(kwh), 0.0) AS REAL) AS total_kwh,
       CAST(COALESCE(SUM("end" - start), 0) / 3600.0 AS REAL) AS hours
FROM meter_readings
WHERE gateway = ?;

-- name: EnergyModels :many
SELECT * FROM energy_models WHERE gateway = ? ORDER BY active DESC, created DESC, id DESC;

-- name: ActiveEnergyModel :one
SELECT * FROM energy_models WHERE gateway = ? AND active = TRUE;

-- name: GetEnergyModel :one
SELECT * FROM energy_models WHERE gateway = ? AND id = ?;

-- name: CountEnergyModels :one
SELECT CAST(count(*) AS INTEGER) FROM energy_models WHERE gateway = ?;

-- name: InsertEnergyModel :one
INSERT INTO energy_models(
    gateway, created, kind, fitted_from, fitted_to, base_kw, ua_kw_per_k,
    knee_c, ua_cold_kw_per_k, capacity_kwh_per_k, lag_hours,
    solar_gain_kw_per_kwm2, occ_kw,
    residual_sd_kwh_day, r2, cv_rmse, weekly_cv_rmse, days, active,
    forecast_daily, forecast_weekly, daily_band_pct, weekly_band_pct, learned_low, learned_high, station_offsets, cooldown, sensors
) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: DeactivateEnergyModels :exec
UPDATE energy_models SET active = FALSE WHERE gateway = ? AND active = TRUE;

-- name: ActivateEnergyModel :execrows
UPDATE energy_models SET active = TRUE WHERE gateway = ? AND id = ?;

-- name: CreateSession :exec
INSERT INTO admin_sessions(token_hash,expires) VALUES(?,?);

-- name: SessionExpiry :one
SELECT expires FROM admin_sessions WHERE token_hash=?;

-- name: RenewSession :execrows
UPDATE admin_sessions SET expires=max(expires,sqlc.arg(expiry))
WHERE token_hash=sqlc.arg(token_hash) AND expires>sqlc.arg(now);

-- name: RevokeSession :exec
DELETE FROM admin_sessions WHERE token_hash=?;

-- name: DeleteExpiredSessions :exec
DELETE FROM admin_sessions WHERE expires<=?;
