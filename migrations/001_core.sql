CREATE TABLE config (
    id INTEGER PRIMARY KEY CHECK(id=1),
    gateway TEXT NOT NULL DEFAULT '',
    last_post INTEGER NOT NULL DEFAULT 0,
    retention INTEGER NOT NULL DEFAULT 365,
    stale INTEGER NOT NULL DEFAULT 600,
    site TEXT NOT NULL DEFAULT 'A building with indoor and outdoor sensors',
    model TEXT NOT NULL DEFAULT 'gpt-5.6-luna',
    effort TEXT NOT NULL DEFAULT 'low',
    secret BLOB NOT NULL
);
INSERT INTO config(id,secret) VALUES(1,randomblob(32));

CREATE TABLE sensors (
    mac TEXT PRIMARY KEY NOT NULL,
    name TEXT NOT NULL DEFAULT '',
    position INTEGER NOT NULL DEFAULT 0,
    hidden BOOLEAN NOT NULL DEFAULT FALSE
);
CREATE TABLE readings (
    id INTEGER PRIMARY KEY,
    mac TEXT NOT NULL REFERENCES sensors(mac),
    stamp INTEGER,
    measured INTEGER NOT NULL,
    received INTEGER NOT NULL,
    temperature REAL NOT NULL,
    humidity REAL NOT NULL,
    pressure REAL NOT NULL,
    UNIQUE (mac, stamp)
);
CREATE INDEX timeline ON readings(mac, measured DESC, id DESC);
CREATE INDEX measurement_time ON readings(measured);
