-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
-- SPDX-License-Identifier: MIT

ALTER TABLE config ADD COLUMN auto_save_analyses BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE config ADD COLUMN analysis_retention INTEGER NOT NULL DEFAULT 365
    CHECK (analysis_retention BETWEEN 1 AND 3650);

CREATE TABLE analysis_reports (
    id TEXT PRIMARY KEY NOT NULL,
    created_at INTEGER NOT NULL,
    focus_start INTEGER NOT NULL,
    focus_end INTEGER NOT NULL,
    baseline_json TEXT NOT NULL,
    timezone TEXT NOT NULL,
    objective TEXT NOT NULL,
    question TEXT NOT NULL DEFAULT '',
    window_key TEXT NOT NULL DEFAULT '',
    model TEXT NOT NULL,
    reasoning_effort TEXT NOT NULL,
    prompt_version TEXT NOT NULL,
    schema_version INTEGER NOT NULL,
    stats_version INTEGER NOT NULL DEFAULT 2,
    report_json TEXT NOT NULL,
    coverage_json TEXT NOT NULL,
    visualizations_json TEXT NOT NULL,
    evidence_json TEXT NOT NULL DEFAULT '{}',
    request_id TEXT NOT NULL UNIQUE,
    noteworthy_count INTEGER NOT NULL DEFAULT 0,
    unusual_count INTEGER NOT NULL DEFAULT 0,
    positive_count INTEGER NOT NULL DEFAULT 0,
    sensor_count INTEGER NOT NULL DEFAULT 0,
    invalidated BOOLEAN NOT NULL DEFAULT FALSE
);

CREATE TABLE analysis_report_sensors (
    report_id TEXT NOT NULL REFERENCES analysis_reports(id) ON DELETE CASCADE,
    mac TEXT NOT NULL,
    sensor_label TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (report_id, mac)
);

CREATE INDEX analysis_reports_created ON analysis_reports(created_at DESC);
CREATE INDEX analysis_report_sensors_mac ON analysis_report_sensors(mac);
