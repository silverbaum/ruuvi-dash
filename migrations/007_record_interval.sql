-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
-- SPDX-License-Identifier: MIT

ALTER TABLE config ADD COLUMN record_interval_seconds INTEGER NOT NULL DEFAULT 0
    CHECK (record_interval_seconds BETWEEN 0 AND 4294967295);
