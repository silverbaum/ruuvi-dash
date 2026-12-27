-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
-- SPDX-License-Identifier: MIT

-- 1. Recreate gateways with a stable opaque ID and per-site description.
CREATE TABLE gateways_new (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    mac TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL DEFAULT '',
    site TEXT NOT NULL DEFAULT '',
    last_post INTEGER NOT NULL DEFAULT 0,
    last_authorization BOOLEAN
);
INSERT INTO gateways_new(mac, name, site, last_post, last_authorization)
SELECT mac, name, (SELECT site FROM config WHERE id = 1), last_post, last_authorization
FROM gateways ORDER BY mac;
DROP TABLE gateways;
ALTER TABLE gateways_new RENAME TO gateways;
UPDATE config SET site = '' WHERE id = 1 AND EXISTS (SELECT 1 FROM gateways);

-- 2. Choose which gateway inherits existing singleton energy data:
--    - 1 gateway: that gateway.
--    - >1 gateways: owner of configured outdoor/indoor sensors or automatic picks,
--      falling back to the first gateway by id.
--    - 0 gateways: '' (pre-pairing bootstrap slot).
CREATE TABLE _migration_target (gateway TEXT NOT NULL);
INSERT INTO _migration_target(gateway)
SELECT COALESCE(
    CASE WHEN (SELECT count(*) FROM gateways) = 1 THEN (SELECT mac FROM gateways LIMIT 1) END,
    (SELECT s.gateway FROM sensors s
     JOIN energy_config ec ON ec.id = 1
     JOIN gateways g ON g.mac = s.gateway
     WHERE ec.outdoor_sensor IS NOT NULL AND ec.outdoor_sensor != '' AND s.mac = ec.outdoor_sensor
     LIMIT 1),
    (SELECT s.gateway FROM sensors s
     JOIN energy_config ec ON ec.id = 1
     JOIN gateways g ON g.mac = s.gateway
     WHERE ec.indoor_sensors IS NOT NULL AND json_valid(ec.indoor_sensors)
       AND s.mac IN (SELECT value FROM json_each(ec.indoor_sensors))
     GROUP BY s.gateway ORDER BY count(*) DESC, g.id LIMIT 1),
    (SELECT s.gateway FROM sensors s
     JOIN gateways g ON g.mac = s.gateway
     WHERE s.pick IN ('outdoor', 'indoor')
     GROUP BY s.gateway
     ORDER BY max(CASE WHEN s.pick = 'outdoor' THEN 1 ELSE 0 END) DESC, count(*) DESC, g.id
     LIMIT 1),
    (SELECT mac FROM gateways ORDER BY id LIMIT 1),
    ''
);

-- 3. Recreate energy tables keyed by gateway.
CREATE TABLE energy_config_new (
    gateway TEXT PRIMARY KEY,
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    public_visible BOOLEAN NOT NULL DEFAULT FALSE,
    area TEXT NOT NULL DEFAULT 'FI' CHECK (area IN ('FI')),
    price_source TEXT NOT NULL DEFAULT 'elering' CHECK (price_source IN ('elering', 'porssisahko')),
    forecast_source TEXT NOT NULL DEFAULT '' CHECK (forecast_source IN ('', 'fmi')),
    latitude REAL,
    longitude REAL,
    vat_percent REAL NOT NULL DEFAULT 25.5 CHECK (vat_percent BETWEEN 0 AND 50),
    margin_c REAL NOT NULL DEFAULT 0 CHECK (margin_c >= 0),
    transfer_day_c REAL NOT NULL DEFAULT 0 CHECK (transfer_day_c >= 0),
    transfer_night_c REAL CHECK (transfer_night_c IS NULL OR transfer_night_c >= 0),
    tax_c REAL NOT NULL DEFAULT 0 CHECK (tax_c >= 0),
    comfort_floor REAL NOT NULL DEFAULT 10,
    frost_floor REAL NOT NULL DEFAULT 5,
    max_heat_kw REAL CHECK (max_heat_kw IS NULL OR max_heat_kw > 0),
    occupied_temp_c REAL NOT NULL DEFAULT 20,
    unoccupied_temp_c REAL NOT NULL DEFAULT 14 CHECK (unoccupied_temp_c < occupied_temp_c),
    manual_targets BOOLEAN NOT NULL DEFAULT FALSE,
    planned_stays TEXT NOT NULL DEFAULT '[]',
    station_id INTEGER,
    resolved_station INTEGER,
    forecast_occupancy TEXT NOT NULL DEFAULT 'auto' CHECK (forecast_occupancy IN ('auto', 'occupied', 'unoccupied')),
    outdoor_sensor TEXT,
    indoor_sensors TEXT,
    CHECK (frost_floor <= comfort_floor)
);
INSERT INTO energy_config_new(
    gateway, enabled, public_visible, area, price_source, forecast_source,
    latitude, longitude, vat_percent, margin_c, transfer_day_c, transfer_night_c,
    tax_c, comfort_floor, frost_floor, max_heat_kw, occupied_temp_c, unoccupied_temp_c,
    manual_targets, planned_stays, station_id, resolved_station, forecast_occupancy,
    outdoor_sensor, indoor_sensors
)
SELECT
    (SELECT gateway FROM _migration_target),
    enabled, public_visible, area, price_source, forecast_source,
    latitude, longitude, vat_percent, margin_c, transfer_day_c, transfer_night_c,
    tax_c, comfort_floor, frost_floor, max_heat_kw, occupied_temp_c, unoccupied_temp_c,
    manual_targets, planned_stays, station_id, resolved_station, forecast_occupancy,
    CASE
        WHEN outdoor_sensor IS NOT NULL AND outdoor_sensor != ''
         AND EXISTS (SELECT 1 FROM sensors s WHERE s.mac = energy_config.outdoor_sensor AND s.gateway != '' AND s.gateway != (SELECT gateway FROM _migration_target))
        THEN NULL
        ELSE outdoor_sensor
    END,
    CASE
        WHEN indoor_sensors IS NOT NULL AND json_valid(indoor_sensors)
         AND EXISTS (SELECT 1 FROM json_each(energy_config.indoor_sensors) je JOIN sensors s ON s.mac = je.value WHERE s.gateway != '' AND s.gateway != (SELECT gateway FROM _migration_target))
        THEN (
            SELECT CASE WHEN count(*) > 0 THEN json_group_array(value) END
            FROM (
                SELECT je.value AS value
                FROM json_each(energy_config.indoor_sensors) je
                LEFT JOIN sensors s ON s.mac = je.value
                WHERE s.mac IS NULL OR s.gateway = '' OR s.gateway = (SELECT gateway FROM _migration_target)
                ORDER BY je.key
            )
        )
        ELSE indoor_sensors
    END
FROM energy_config WHERE id = 1;
INSERT OR IGNORE INTO energy_config_new(gateway)
SELECT mac FROM gateways;
DROP TABLE energy_config;
ALTER TABLE energy_config_new RENAME TO energy_config;

CREATE TABLE weather_forecast_new (
    gateway TEXT NOT NULL,
    start INTEGER NOT NULL,
    temperature REAL NOT NULL,
    wind REAL,
    issued INTEGER NOT NULL,
    source TEXT NOT NULL,
    PRIMARY KEY (gateway, start)
);
INSERT INTO weather_forecast_new(gateway, start, temperature, wind, issued, source)
SELECT (SELECT gateway FROM _migration_target), start, temperature, wind, issued, source
FROM weather_forecast;
DROP TABLE weather_forecast;
ALTER TABLE weather_forecast_new RENAME TO weather_forecast;

CREATE TABLE _meter_readings_old (
    start INTEGER NOT NULL,
    "end" INTEGER NOT NULL,
    kwh REAL NOT NULL,
    spot_c REAL,
    import_id INTEGER NOT NULL
);
INSERT INTO _meter_readings_old(start, "end", kwh, spot_c, import_id)
SELECT start, "end", kwh, spot_c, import_id FROM meter_readings;
DROP TABLE meter_readings;

CREATE TABLE meter_imports_new (
    id INTEGER PRIMARY KEY,
    gateway TEXT NOT NULL,
    sha256 BLOB NOT NULL,
    filename TEXT NOT NULL,
    imported INTEGER NOT NULL,
    rows INTEGER NOT NULL,
    first INTEGER NOT NULL,
    last INTEGER NOT NULL,
    UNIQUE (gateway, sha256)
);
INSERT INTO meter_imports_new(id, gateway, sha256, filename, imported, rows, first, last)
SELECT id, (SELECT gateway FROM _migration_target), sha256, filename, imported, rows, first, last
FROM meter_imports;
DROP TABLE meter_imports;
ALTER TABLE meter_imports_new RENAME TO meter_imports;

CREATE TABLE meter_readings (
    gateway TEXT NOT NULL,
    start INTEGER NOT NULL,
    "end" INTEGER NOT NULL CHECK ("end" > start),
    kwh REAL NOT NULL CHECK (kwh >= 0),
    spot_c REAL,
    import_id INTEGER NOT NULL REFERENCES meter_imports(id),
    PRIMARY KEY (gateway, start)
);
INSERT INTO meter_readings(gateway, start, "end", kwh, spot_c, import_id)
SELECT (SELECT gateway FROM _migration_target), start, "end", kwh, spot_c, import_id
FROM _meter_readings_old;
DROP TABLE _meter_readings_old;

CREATE TABLE energy_models_new (
    id INTEGER PRIMARY KEY,
    gateway TEXT NOT NULL,
    created INTEGER NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('seed', 'fit')),
    fitted_from INTEGER,
    fitted_to INTEGER,
    base_kw REAL NOT NULL,
    ua_kw_per_k REAL NOT NULL CHECK (ua_kw_per_k > 0),
    knee_c REAL,
    ua_cold_kw_per_k REAL,
    capacity_kwh_per_k REAL,
    lag_hours REAL NOT NULL DEFAULT 0,
    residual_sd_kwh_day REAL,
    r2 REAL,
    cv_rmse REAL,
    days INTEGER,
    active BOOLEAN NOT NULL DEFAULT FALSE,
    solar_gain_kw_per_kwm2 REAL NOT NULL DEFAULT 0 CHECK (solar_gain_kw_per_kwm2 >= 0),
    occ_kw REAL NOT NULL DEFAULT 0 CHECK (occ_kw >= 0),
    weekly_cv_rmse REAL,
    forecast_daily REAL,
    forecast_weekly REAL,
    daily_band_pct REAL,
    weekly_band_pct REAL,
    learned_low REAL,
    learned_high REAL,
    station_offsets TEXT NOT NULL DEFAULT '',
    cooldown TEXT NOT NULL DEFAULT '',
    sensors TEXT NOT NULL DEFAULT ''
);
INSERT INTO energy_models_new(
    id, gateway, created, kind, fitted_from, fitted_to, base_kw, ua_kw_per_k,
    knee_c, ua_cold_kw_per_k, capacity_kwh_per_k, lag_hours, residual_sd_kwh_day,
    r2, cv_rmse, days, active, solar_gain_kw_per_kwm2, occ_kw, weekly_cv_rmse,
    forecast_daily, forecast_weekly, daily_band_pct, weekly_band_pct,
    learned_low, learned_high, station_offsets, cooldown, sensors
)
SELECT
    id, (SELECT gateway FROM _migration_target), created, kind, fitted_from, fitted_to, base_kw, ua_kw_per_k,
    knee_c, ua_cold_kw_per_k, capacity_kwh_per_k, lag_hours, residual_sd_kwh_day,
    r2, cv_rmse, days, active, solar_gain_kw_per_kwm2, occ_kw, weekly_cv_rmse,
    forecast_daily, forecast_weekly, daily_band_pct, weekly_band_pct,
    learned_low, learned_high, station_offsets, cooldown, sensors
FROM energy_models;
DROP TABLE energy_models;
ALTER TABLE energy_models_new RENAME TO energy_models;
CREATE UNIQUE INDEX one_active_model ON energy_models(gateway) WHERE active;

INSERT INTO energy_models(gateway, created, kind, base_kw, ua_kw_per_k, lag_hours, active)
SELECT g.mac, CAST(strftime('%s', 'now') AS INTEGER), 'seed', 0.35, 0.198, 0, TRUE
FROM gateways g
WHERE g.mac != (SELECT gateway FROM _migration_target)
  AND NOT EXISTS (SELECT 1 FROM energy_models em WHERE em.gateway = g.mac);

DROP TABLE _migration_target;

-- 4. Scope saved analysis reports to a gateway when unambiguous.
ALTER TABLE analysis_reports ADD COLUMN gateway TEXT NOT NULL DEFAULT '';
UPDATE analysis_reports SET gateway = COALESCE((
    SELECT CASE
        WHEN count(DISTINCT s.gateway) = 1 AND MIN(s.gateway) != '' AND count(s.mac) = count(ars.mac)
        THEN MIN(s.gateway)
        ELSE ''
    END
    FROM analysis_report_sensors ars
    LEFT JOIN sensors s ON s.mac = ars.mac
    WHERE ars.report_id = analysis_reports.id
), '');
CREATE INDEX analysis_reports_gateway ON analysis_reports(gateway, created_at DESC);
