-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
-- SPDX-License-Identifier: MIT

ALTER TABLE sensors ADD COLUMN role TEXT NOT NULL DEFAULT ''
    CHECK (role IN ('', 'outdoor', 'indoor'));

CREATE TABLE energy_config (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    public_visible BOOLEAN NOT NULL DEFAULT TRUE,
    area TEXT NOT NULL DEFAULT 'FI' CHECK (area IN ('FI')),
    price_source TEXT NOT NULL DEFAULT 'elering' CHECK (price_source IN ('elering', 'porssisahko')),
    forecast_source TEXT NOT NULL DEFAULT '' CHECK (forecast_source IN ('', 'fmi')),
    latitude REAL,
    longitude REAL,
    vat_percent REAL NOT NULL DEFAULT 25.5 CHECK (vat_percent BETWEEN 0 AND 50),
    margin_c REAL NOT NULL DEFAULT 0 CHECK (margin_c >= 0),
    transfer_day_c REAL NOT NULL DEFAULT 0 CHECK (transfer_day_c >= 0),
    transfer_night_c REAL CHECK (transfer_night_c IS NULL OR transfer_night_c >= 0),
    tax_c REAL NOT NULL DEFAULT 0 CHECK (tax_c >= 0),
    comfort_floor REAL NOT NULL DEFAULT 10,
    frost_floor REAL NOT NULL DEFAULT 5,
    max_heat_kw REAL CHECK (max_heat_kw IS NULL OR max_heat_kw > 0),
    CHECK (frost_floor <= comfort_floor)
);
INSERT INTO energy_config(id) VALUES (1);

CREATE TABLE spot_prices (
    area TEXT NOT NULL,
    start INTEGER NOT NULL,
    "end" INTEGER NOT NULL CHECK ("end" > start),
    eur_mwh REAL NOT NULL,
    source TEXT NOT NULL,
    fetched INTEGER NOT NULL,
    PRIMARY KEY (area, start)
);

CREATE TABLE weather_forecast (
    start INTEGER PRIMARY KEY,
    temperature REAL NOT NULL,
    wind REAL,
    issued INTEGER NOT NULL,
    source TEXT NOT NULL
);

CREATE TABLE meter_imports (
    id INTEGER PRIMARY KEY,
    sha256 BLOB NOT NULL UNIQUE,
    filename TEXT NOT NULL,
    imported INTEGER NOT NULL,
    rows INTEGER NOT NULL,
    first INTEGER NOT NULL,
    last INTEGER NOT NULL
);

CREATE TABLE meter_readings (
    start INTEGER PRIMARY KEY,
    "end" INTEGER NOT NULL CHECK ("end" > start),
    kwh REAL NOT NULL CHECK (kwh >= 0),
    spot_c REAL,
    import_id INTEGER NOT NULL REFERENCES meter_imports(id)
);

CREATE TABLE energy_models (
    id INTEGER PRIMARY KEY,
    created INTEGER NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('seed', 'fit')),
    fitted_from INTEGER,
    fitted_to INTEGER,
    base_kw REAL NOT NULL,
    ua_kw_per_k REAL NOT NULL CHECK (ua_kw_per_k > 0),
    knee_c REAL,
    ua_cold_kw_per_k REAL,
    capacity_kwh_per_k REAL,
    lag_hours REAL NOT NULL DEFAULT 0,
    residual_sd_kwh_day REAL,
    r2 REAL,
    cv_rmse REAL,
    days INTEGER,
    active BOOLEAN NOT NULL DEFAULT FALSE
);
CREATE UNIQUE INDEX one_active_model ON energy_models(active) WHERE active;
