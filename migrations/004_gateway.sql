-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
-- SPDX-License-Identifier: MIT

-- Retain an explicit tag id when it differs from the tag map key.
ALTER TABLE readings ADD COLUMN tag_id TEXT;
-- Remember only the presence of the header on the last accepted packet.
ALTER TABLE config ADD COLUMN last_authorization BOOLEAN;
