-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
-- SPDX-License-Identifier: MIT

ALTER TABLE config ADD COLUMN record_on_change BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE config ADD COLUMN max_interval_seconds INTEGER NOT NULL DEFAULT 300
    CHECK (max_interval_seconds BETWEEN 1 AND 4294967295);
ALTER TABLE config ADD COLUMN temperature_change REAL NOT NULL DEFAULT 0.1 CHECK (temperature_change > 0);
ALTER TABLE config ADD COLUMN humidity_change REAL NOT NULL DEFAULT 0.5 CHECK (humidity_change > 0);
ALTER TABLE config ADD COLUMN pressure_change REAL NOT NULL DEFAULT 0.05 CHECK (pressure_change > 0);
ALTER TABLE config ADD COLUMN acceleration_change REAL NOT NULL DEFAULT 0.2 CHECK (acceleration_change > 0);

-- Keep the last live value as history when switching to storing every reading.
CREATE TRIGGER keep_live_readings AFTER UPDATE OF record_on_change, record_interval_seconds ON config
WHEN (OLD.record_on_change OR OLD.record_interval_seconds > 0)
    AND NOT NEW.record_on_change AND NEW.record_interval_seconds = 0
BEGIN
    UPDATE readings SET provisional = FALSE
    WHERE provisional AND id IN (
        SELECT (SELECT id FROM readings WHERE mac=s.mac ORDER BY measured DESC, id DESC LIMIT 1)
        FROM sensors s
    );
END;
