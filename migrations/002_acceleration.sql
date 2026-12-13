-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
-- SPDX-License-Identifier: MIT

ALTER TABLE readings ADD COLUMN accel_x REAL;
ALTER TABLE readings ADD COLUMN accel_y REAL;
ALTER TABLE readings ADD COLUMN accel_z REAL;
ALTER TABLE readings ADD COLUMN acceleration REAL GENERATED ALWAYS AS (
    sqrt(accel_x * accel_x + accel_y * accel_y + accel_z * accel_z)
) VIRTUAL;
