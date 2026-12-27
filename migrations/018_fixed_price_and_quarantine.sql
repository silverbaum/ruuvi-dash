-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
-- SPDX-License-Identifier: MIT

-- Remember sensors quarantined by migration 017 so the next report from a
-- configured gateway can show them again without restoring manual hiding.
-- Databases already at version 17 did not have the marker table yet.
CREATE TABLE IF NOT EXISTS quarantined_sensors (
    mac TEXT PRIMARY KEY NOT NULL,
    hidden_before BOOLEAN NOT NULL DEFAULT FALSE
);
CREATE TABLE IF NOT EXISTS _migration_017_marker (id INTEGER PRIMARY KEY);
INSERT OR IGNORE INTO quarantined_sensors(mac, hidden_before)
SELECT mac, FALSE FROM sensors
WHERE hidden = TRUE AND gateway = '' AND pick = '' AND ownership = ''
  AND NOT EXISTS (SELECT 1 FROM _migration_017_marker);
DROP TABLE IF EXISTS _migration_017_marker;

-- A fixed-price contract is a per-site all-in price in c/kWh including VAT.
ALTER TABLE energy_config ADD COLUMN fixed_price_c REAL
    CHECK (fixed_price_c IS NULL OR (fixed_price_c >= 0 AND fixed_price_c <= 1000));
