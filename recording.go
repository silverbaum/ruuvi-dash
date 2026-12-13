// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"database/sql"
	"errors"
	"math"

	"github.com/silverbaum/ruuvi-dash/internal/db"
)

func record(ctx context.Context, q *db.Queries, row db.RecordParams, policy db.RecordingRow) (int64, error) {
	if !policy.RecordOnChange && policy.RecordIntervalSeconds == 0 {
		return q.Record(ctx, row)
	}
	latest, err := q.Latest(ctx, row.Mac)
	if errors.Is(err, sql.ErrNoRows) {
		return q.Record(ctx, row)
	}
	if err != nil {
		return 0, err
	}

	keep, err := keepSample(ctx, q, row, latest, policy)
	if err != nil {
		return 0, err
	}
	current := row.Measured >= latest.Measured
	if !keep && !current {
		return 0, nil
	}
	row.Provisional = !keep
	// Insert first so a duplicate stamp never evicts the live reading.
	n, err := q.Record(ctx, row)
	if err == nil && n > 0 && current && latest.Provisional {
		err = q.RemoveProvisional(ctx, latest.ID)
	}
	return n, err
}

func keepSample(ctx context.Context, q *db.Queries, row db.RecordParams, latest db.Reading, policy db.RecordingRow) (bool, error) {
	if !policy.RecordOnChange {
		// Fixed spacing applies on both sides of a late arrival.
		gap := policy.RecordIntervalSeconds
		nearby, err := q.NearbySample(ctx, db.NearbySampleParams{
			Mac: row.Mac, LowerBound: row.Measured - gap, UpperBound: row.Measured + gap,
		})
		return nearby == 0, err
	}

	// A live update must not reset the clock or hide accumulated drift.
	base := latest
	if latest.Provisional || row.Measured < latest.Measured {
		var err error
		base, err = q.PreviousSample(ctx, db.PreviousSampleParams{Mac: row.Mac, Measured: row.Measured})
		if errors.Is(err, sql.ErrNoRows) && row.Measured < latest.Measured {
			// A backfill can predate the entire retained history.
			base, err = q.NextSample(ctx, db.NextSampleParams{Mac: row.Mac, Measured: row.Measured})
		}
		if errors.Is(err, sql.ErrNoRows) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
	}
	elapsed := row.Measured - base.Measured
	return elapsed >= policy.MaxIntervalSeconds || elapsed <= -policy.MaxIntervalSeconds ||
		changed(row, base, policy), nil
}

func changed(row db.RecordParams, base db.Reading, policy db.RecordingRow) bool {
	// Allow for rounding when subtracting decimal sensor values at the threshold.
	reached := func(delta, threshold float64) bool {
		return math.Abs(delta) >= threshold-1e-12
	}
	if reached(row.Temperature-base.Temperature, policy.TemperatureChange) ||
		reached(row.Humidity-base.Humidity, policy.HumidityChange) ||
		reached(row.Pressure-base.Pressure, policy.PressureChange) {
		return true
	}

	if row.AccelX.Valid != base.AccelX.Valid || row.AccelY.Valid != base.AccelY.Valid || row.AccelZ.Valid != base.AccelZ.Valid {
		return true
	}
	dx := row.AccelX.Float64 - base.AccelX.Float64
	dy := row.AccelY.Float64 - base.AccelY.Float64
	dz := row.AccelZ.Float64 - base.AccelZ.Float64
	return reached(math.Hypot(math.Hypot(dx, dy), dz), policy.AccelerationChange)
}
