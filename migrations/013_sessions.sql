-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
-- SPDX-License-Identifier: MIT

CREATE TABLE admin_sessions (
    token_hash TEXT PRIMARY KEY NOT NULL,
    expires INTEGER NOT NULL
);
CREATE INDEX admin_sessions_expiry ON admin_sessions(expires);
