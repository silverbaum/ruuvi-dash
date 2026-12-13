-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
-- SPDX-License-Identifier: MIT

ALTER TABLE config ADD COLUMN inactive_hours INTEGER NOT NULL DEFAULT 24;
ALTER TABLE config ADD COLUMN archive_days INTEGER NOT NULL DEFAULT 7;
UPDATE config SET inactive_hours = max(24, stale / 3600 + 1);
UPDATE config SET archive_days = max(7, inactive_hours / 24 + 1);
ALTER TABLE sensors ADD COLUMN pinned BOOLEAN NOT NULL DEFAULT FALSE;

-- Measurement bounds survive retention. Only the count tracks retained rows.
CREATE TABLE sensor_activity (
    mac TEXT PRIMARY KEY NOT NULL REFERENCES sensors(mac) ON DELETE CASCADE,
    first INTEGER NOT NULL,
    last INTEGER NOT NULL,
    samples INTEGER NOT NULL CHECK (samples >= 0)
);

INSERT INTO sensor_activity
SELECT mac, min(measured), max(measured), count(*) FROM readings GROUP BY mac;

CREATE TRIGGER reading_recorded AFTER INSERT ON readings
BEGIN
    INSERT INTO sensor_activity(mac, first, last, samples)
    VALUES (NEW.mac, NEW.measured, NEW.measured, 1)
    ON CONFLICT(mac) DO UPDATE SET
        first = min(first, NEW.measured),
        last = max(last, NEW.measured),
        samples = samples + 1;
END;

CREATE TRIGGER reading_removed AFTER DELETE ON readings
BEGIN
    UPDATE sensor_activity SET samples = samples - 1 WHERE mac = OLD.mac;
END;
