-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
-- SPDX-License-Identifier: MIT

-- NULL picks sensors automatically. An empty outdoor_sensor means none, so
-- FMI observations stand in. indoor_sensors is a JSON array of sensor IDs.
ALTER TABLE energy_config ADD COLUMN outdoor_sensor TEXT;
ALTER TABLE energy_config ADD COLUMN indoor_sensors TEXT;
-- The sensors a model was fitted with, to notice when they change.
ALTER TABLE energy_models ADD COLUMN sensors TEXT NOT NULL DEFAULT '';
-- The saved automatic pick. Blank means not decided yet.
ALTER TABLE sensors ADD COLUMN pick TEXT NOT NULL DEFAULT ''
    CHECK (pick IN ('', 'outdoor', 'indoor', 'other'));

-- Existing roles become manual choices, so energy figures stay the same.
UPDATE energy_config SET
    outdoor_sensor = coalesce((SELECT mac FROM sensors WHERE role = 'outdoor'), ''),
    indoor_sensors = (SELECT CASE WHEN count(*) > 0 THEN json_group_array(mac) END FROM sensors WHERE role = 'indoor')
WHERE EXISTS (SELECT 1 FROM sensors WHERE role != '');
UPDATE energy_models SET sensors =
    coalesce((SELECT mac FROM sensors WHERE role = 'outdoor' AND NOT hidden), '') || '|' ||
    coalesce((SELECT group_concat(mac, ' ') FROM (SELECT mac FROM sensors WHERE role = 'indoor' AND NOT hidden ORDER BY mac)), '')
WHERE kind = 'fit' AND EXISTS (SELECT 1 FROM sensors WHERE role != '');

-- Keep the location as a note unless the name already says it. The longest
-- location and description together need more than the old 500 characters.
ALTER TABLE sensors ADD COLUMN notes TEXT NOT NULL DEFAULT '' CHECK (length(notes) <= 600);
UPDATE sensors SET notes = description;
ALTER TABLE sensors DROP COLUMN description;
ALTER TABLE sensors RENAME COLUMN notes TO description;
UPDATE sensors SET description = trim('Location: ' || replace(location_type, '_', ' ') || '. ' || description)
WHERE location_type NOT IN ('', 'other')
  AND instr(lower(name), replace(lower(location_type), '_', ' ')) = 0;

ALTER TABLE sensors DROP COLUMN role;
ALTER TABLE sensors DROP COLUMN location_type;
