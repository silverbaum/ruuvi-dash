-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
-- SPDX-License-Identifier: MIT

ALTER TABLE energy_config ADD COLUMN occupied_temp_c REAL NOT NULL DEFAULT 20;
ALTER TABLE energy_config ADD COLUMN unoccupied_temp_c REAL NOT NULL DEFAULT 14 CHECK (unoccupied_temp_c < occupied_temp_c);
ALTER TABLE energy_config ADD COLUMN manual_targets BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE energy_config ADD COLUMN planned_stays TEXT NOT NULL DEFAULT '[]';
ALTER TABLE energy_config ADD COLUMN station_id INTEGER;
ALTER TABLE energy_config ADD COLUMN resolved_station INTEGER;
ALTER TABLE energy_config ADD COLUMN forecast_occupancy TEXT NOT NULL DEFAULT 'auto' CHECK (forecast_occupancy IN ('auto', 'occupied', 'unoccupied'));
UPDATE energy_config SET public_visible = FALSE WHERE NOT enabled;

CREATE TABLE weather_observations (
    station INTEGER NOT NULL,
    start INTEGER NOT NULL,
    temperature REAL NOT NULL,
    PRIMARY KEY (station, start)
);

ALTER TABLE energy_models ADD COLUMN solar_gain_kw_per_kwm2 REAL NOT NULL DEFAULT 0 CHECK (solar_gain_kw_per_kwm2 >= 0);
ALTER TABLE energy_models ADD COLUMN occ_kw REAL NOT NULL DEFAULT 0 CHECK (occ_kw >= 0);
ALTER TABLE energy_models ADD COLUMN weekly_cv_rmse REAL;
ALTER TABLE energy_models ADD COLUMN forecast_daily REAL;
ALTER TABLE energy_models ADD COLUMN forecast_weekly REAL;
ALTER TABLE energy_models ADD COLUMN daily_band_pct REAL;
ALTER TABLE energy_models ADD COLUMN weekly_band_pct REAL;
ALTER TABLE energy_models ADD COLUMN learned_low REAL;
ALTER TABLE energy_models ADD COLUMN learned_high REAL;
ALTER TABLE energy_models ADD COLUMN station_offsets TEXT NOT NULL DEFAULT '';
ALTER TABLE energy_models ADD COLUMN cooldown TEXT NOT NULL DEFAULT '';

-- The importer now rejects readings that are off the quarter-hour grid,
-- implausible or overlapping. Drop any stored before that; where two overlap,
-- the later import (or the later row of one file) goes.
DELETE FROM meter_readings
WHERE start % 900 != 0
   OR "end" - start NOT IN (900, 3600)
   OR ("end" - start = 3600 AND start % 3600 != 0)
   OR NOT (kwh BETWEEN 0 AND 1000.0 * ("end" - start) / 3600)
   OR spot_c NOT BETWEEN -100 AND 1000;
DELETE FROM meter_readings
WHERE EXISTS (
    SELECT 1 FROM meter_readings AS o
    WHERE o.start > meter_readings.start - 3600 AND o.start < meter_readings."end"
      AND o."end" > meter_readings.start AND o.start != meter_readings.start
      AND (o.import_id < meter_readings.import_id OR (o.import_id = meter_readings.import_id AND o.start < meter_readings.start))
);
