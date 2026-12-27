-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
-- SPDX-License-Identifier: MIT

UPDATE config SET site='' WHERE EXISTS (SELECT 1 FROM gateways);

-- Quarantine data left by removal in earlier multi-site builds. Do not
-- destroy retained measurements on upgrade or silently restore old picks.
UPDATE analysis_reports SET invalidated=TRUE
WHERE gateway!='' AND gateway NOT IN (SELECT mac FROM gateways);
CREATE TABLE quarantined_sensors (
    mac TEXT PRIMARY KEY NOT NULL,
    hidden_before BOOLEAN NOT NULL
);
INSERT INTO quarantined_sensors(mac, hidden_before)
SELECT mac, hidden FROM sensors
WHERE gateway!='' AND gateway NOT IN (SELECT mac FROM gateways);
CREATE TABLE _migration_017_marker (id INTEGER PRIMARY KEY);
INSERT INTO _migration_017_marker VALUES (1);
UPDATE sensors SET hidden=TRUE, gateway='', gateway_seen=0, pick=''
WHERE gateway!='' AND gateway NOT IN (SELECT mac FROM gateways);

-- Keep the source the poller actually used before upgrading. FI is the
-- only supported bidding area, even before the first gateway pairs.
CREATE TABLE price_feeds (
    area TEXT PRIMARY KEY NOT NULL,
    price_source TEXT NOT NULL CHECK (price_source IN ('elering', 'porssisahko'))
);
INSERT INTO price_feeds(area, price_source)
SELECT 'FI', coalesce((
    SELECT price_source FROM energy_config
    WHERE area='FI' ORDER BY enabled DESC, gateway LIMIT 1
), 'elering');
ALTER TABLE energy_config DROP COLUMN price_source;

-- A delayed reading can predate an earlier registration of the same tag.
-- Identify the ownership period independently of measurement timestamps.
ALTER TABLE sensors ADD COLUMN ownership TEXT NOT NULL DEFAULT '';
UPDATE sensors SET ownership=hex(randomblob(16)) WHERE gateway!='';
CREATE INDEX sensors_gateway_visible ON sensors(gateway, hidden);
