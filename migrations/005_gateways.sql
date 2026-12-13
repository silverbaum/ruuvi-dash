-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
-- SPDX-License-Identifier: MIT

CREATE TABLE gateways (
    mac TEXT PRIMARY KEY NOT NULL,
    last_post INTEGER NOT NULL DEFAULT 0,
    last_authorization BOOLEAN
);

INSERT INTO gateways(mac, last_post, last_authorization)
SELECT upper(trim(gateway)), last_post, last_authorization
FROM config
WHERE trim(gateway) <> '';
