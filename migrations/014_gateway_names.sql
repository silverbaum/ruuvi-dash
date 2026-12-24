-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
-- SPDX-License-Identifier: MIT

ALTER TABLE gateways ADD COLUMN name TEXT NOT NULL DEFAULT '';

-- The gateway a sensor belongs to, and when that gateway last reported it.
ALTER TABLE sensors ADD COLUMN gateway TEXT NOT NULL DEFAULT '';
ALTER TABLE sensors ADD COLUMN gateway_seen INTEGER NOT NULL DEFAULT 0;
UPDATE sensors SET gateway = (SELECT mac FROM gateways)
WHERE (SELECT count(*) FROM gateways) = 1;

-- One inactive state replaces the inactive and archived ones.
ALTER TABLE config DROP COLUMN inactive_hours;
ALTER TABLE config RENAME COLUMN archive_days TO inactive_days;
ALTER TABLE config ADD COLUMN hide_inactive BOOLEAN NOT NULL DEFAULT TRUE;
