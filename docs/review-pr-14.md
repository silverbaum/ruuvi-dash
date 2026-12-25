# Review of PR 14 · Dashboard, gateways and automatic sensors

Reviewed `4fbb462` against `main` at `beb3b0b`. I recommend changes before merging, especially because the migration can permanently discard user data.

## High priority — Preserve locations when the description is full

`migrations/015_automatic_sensors.sql:25–31` skips the copy when the combined note exceeds 500 characters, then drops the source column unconditionally. The previous settings API accepts a 500-character description and a separate location.

I ran migration 015 in SQLite with a sensor named `Tag 1`, location `bedroom`, and 500 characters of description. The description survived unchanged and the location disappeared. Keep the original value in a separate field for overflow cases or expand the storage and editing limits together. Add a migration test that verifies both values survive a subsequent settings save.

## Medium priority — Allow a live outdoor spare to replace a silent sensor

`energy_sensors.go:235–237, 398–406` treats fewer than 48 recent readings in hourly buckets as evidence to keep a saved pick, even with zero readings. The fast path can therefore keep a dead sensor indefinitely. Even a full recalculation retains the outdoor assignment and skips the spare.

I called `guessPicks` with A (Piha, saved as outdoor, no data in 30 days) and B (Yard, saved as other, −5 °C one hour ago). It returned A as outdoor and B as other. The existing takeover test covers hiding, renaming and forgetting, but a failed battery does none of these. Define an expiry for silent automatic picks and apply it before the fast path and during candidate selection. Test by advancing the clock while only B continues reporting.

## Medium priority — Require overlapping cold days before inferring an indoor sensor

`energy_sensors.go:318–351` counts cold days across the reference history independently of the candidate's dates. With no overlap, `follows` returns zero, which passes the indoor threshold. An unheated space observed only in warm weather can then affect the indoor temperature estimate.

I passed `guessPicks` seven full days of hourly station data at −5 °C, a seven-day gap, then seven days of readings at 21 °C from an unnamed sensor with no concurrent station data. It returned indoor. Count cold days only where both series have daily means and leave the sensor undecided until at least five such cold days exist. Cover disjoint dates and four versus five overlapping cold days.

## Verification

The existing Go suite (`go test ./...`) and all 22 web unit tests (`cd web && npm test`) passed at the reviewed commit. The two additional Go probes and the SQLite reproduction above ran separately. Browser and Docker tests were outside this review.
