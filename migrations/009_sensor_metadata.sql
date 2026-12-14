-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
-- SPDX-License-Identifier: MIT

ALTER TABLE sensors ADD COLUMN location_type TEXT NOT NULL DEFAULT ''
    CHECK (length(location_type) <= 64);
ALTER TABLE sensors ADD COLUMN description TEXT NOT NULL DEFAULT ''
    CHECK (length(description) <= 500);
ALTER TABLE sensors ADD COLUMN temp_min REAL;
ALTER TABLE sensors ADD COLUMN temp_max REAL;
ALTER TABLE sensors ADD COLUMN humidity_min REAL
    CHECK (humidity_min IS NULL OR (humidity_min >= 0 AND humidity_min <= 100));
ALTER TABLE sensors ADD COLUMN humidity_max REAL
    CHECK (humidity_max IS NULL OR (humidity_max >= 0 AND humidity_max <= 100));
ALTER TABLE sensors ADD COLUMN movement_expected BOOLEAN;

CREATE TRIGGER check_sensor_metadata_insert BEFORE INSERT ON sensors
WHEN (NEW.temp_min IS NOT NULL AND NEW.temp_max IS NOT NULL AND NEW.temp_min > NEW.temp_max)
  OR (NEW.humidity_min IS NOT NULL AND NEW.humidity_max IS NOT NULL AND NEW.humidity_min > NEW.humidity_max)
BEGIN
    SELECT RAISE(ABORT, 'invalid expected range');
END;

CREATE TRIGGER check_sensor_metadata_update BEFORE UPDATE OF temp_min, temp_max, humidity_min, humidity_max ON sensors
WHEN (NEW.temp_min IS NOT NULL AND NEW.temp_max IS NOT NULL AND NEW.temp_min > NEW.temp_max)
  OR (NEW.humidity_min IS NOT NULL AND NEW.humidity_max IS NOT NULL AND NEW.humidity_min > NEW.humidity_max)
BEGIN
    SELECT RAISE(ABORT, 'invalid expected range');
END;
