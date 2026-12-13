-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
-- SPDX-License-Identifier: MIT

ALTER TABLE readings ADD COLUMN provisional BOOLEAN NOT NULL DEFAULT FALSE;
