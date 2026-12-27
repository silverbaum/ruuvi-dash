// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/csv"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/silverbaum/ruuvi-dash/internal/db"
)

type span struct {
	start, end, bucket int64
	period             int
}

func (w window) spans(now int64) []span {
	start := now - w.hours*3600
	var spans []span
	if w.hours == 1 {
		for day := int64(3); day > 0; day-- {
			end := now - day*86400
			spans = append(spans, span{end - 3600, end, w.baselineMinutes * 60, 1})
		}
	} else {
		spans = append(spans, span{now - w.lookback*3600, start, w.baselineMinutes * 60, 1})
	}
	return append(spans, span{start, now, w.focusMinutes * 60, 0})
}

type weighted struct {
	seconds      int64
	mean, lo, hi float64
	seen         bool
}

func (s *weighted) add(v float64, duration int64) {
	if !s.seen || v < s.lo {
		s.lo = v
	}
	if !s.seen || v > s.hi {
		s.hi = v
	}
	s.seen = true
	if duration > 0 {
		s.seconds += duration
		s.mean += (v - s.mean) * float64(duration) / float64(s.seconds)
	}
}

func (s weighted) average() string {
	if s.seconds == 0 {
		return ""
	}
	return number(s.mean)
}

type interval struct {
	at int64
	weighted
}

type stats struct {
	weighted
	n                                int
	m2, meanT, varianceT, covariance float64
	lower, upper                     []moment
	rise, drop                       change
	buckets                          []interval
}

func (s *stats) track(p moment, start, end, bucket int64, observed bool) {
	if observed {
		s.n++
		s.lower = extreme(s.lower, p, 1, &s.rise)
		s.upper = extreme(s.upper, p, -1, &s.drop)
	}
	old := s.mean
	s.add(p.v, end-start)
	if end > start {
		// Integrate a constant reading over its supported interval. Time within
		// the interval has variance duration²/12 around its midpoint.
		d := float64(end - start)
		dt := float64(start) + d/2 - s.meanT
		s.meanT += dt * d / float64(s.seconds)
		s.varianceT += d * (dt*(float64(start)+d/2-s.meanT) + d*d/12)
		s.covariance += d * dt * (p.v - s.mean)
		s.m2 += d * (p.v - old) * (p.v - s.mean)
	}
	for {
		at := start / bucket * bucket
		if len(s.buckets) == 0 || s.buckets[len(s.buckets)-1].at != at {
			s.buckets = append(s.buckets, interval{at: at})
		}
		until := min(end, at+bucket)
		s.buckets[len(s.buckets)-1].add(p.v, until-start)
		if until == end {
			break
		}
		start = until
	}
}

type coverage struct {
	Sensor     string  `json:"sensor"`
	Focus      float64 `json:"focus"`
	Baseline   float64 `json:"baseline"`
	LongestGap int64   `json:"longestGap"`
	Fresh      bool    `json:"fresh"`
}

type sensorReport struct {
	group               [2][4]stats
	lastEnd, longestGap int64
}

func (r *sensorReport) include(p point, until int64, spans []analysisSpan) {
	values := p.values()
	for _, part := range spans {
		start, end := max(p.Time, part.Start), min(until, part.End)
		observed := p.Time > part.Start && p.Time <= part.End
		if end <= start && !observed {
			continue
		}
		if part.Period == 0 {
			r.longestGap = max(r.longestGap, start-r.lastEnd)
			r.lastEnd = end
		}
		for i, v := range values {
			if !math.IsNaN(v) {
				r.group[part.Period][i].track(moment{p.Time, v}, start, end, part.Bucket, observed)
			}
		}
	}
}

func clock(t int64) string { return time.Unix(t, 0).UTC().Format("2006-01-02 15:04:05") }

func localClock(t int64, zone *time.Location) string {
	return time.Unix(t, 0).In(zone).Format(time.RFC3339)
}

func (c change) fields(zone *time.Location) []string {
	if c.amount == 0 {
		return []string{"", "", ""}
	}
	return []string{number(c.amount), localClock(c.start, zone), localClock(c.end, zone)}
}

func (s *stats) write(writer *csv.Writer, label, metric, period string, baseline *stats, zone *time.Location, ids changeIDs) {
	if !s.seen {
		return
	}
	sd, trend, delta, z := "", "", "", ""
	if s.seconds > 0 {
		sd = number(math.Sqrt(s.m2 / float64(s.seconds)))
		if s.varianceT > 0 && s.n >= 2 {
			trend = number(s.covariance / s.varianceT * 3600)
		}
		if period == "focus" && baseline.seconds > 0 {
			delta = number(s.mean - baseline.mean)
			if baseline.m2 > 0 {
				z = number((s.mean - baseline.mean) / math.Sqrt(baseline.m2/float64(baseline.seconds)))
			}
		}
	}
	row := []string{"comparison", label, metric, period, strconv.Itoa(s.n), s.average(), number(s.lo), number(s.hi), sd, trend, delta, z}
	row = append(row, s.rise.fields(zone)...)
	row = append(row, s.drop.fields(zone)...)
	writer.Write(append(row, strconv.FormatInt(s.seconds, 10), ids.shift, ids.rise, ids.drop))
}

// changeIDs are the evidence ids printed on a focus comparison row.
type changeIDs struct{ shift, rise, drop string }

var bucketDigits = [4]int{2, 1, 2, 1}

// bucketColumns lists the selected metrics that have bucket columns, in report metric order.
func bucketColumns(selected []string) []int {
	var cols []int
	for i, name := range metricNameByIdx {
		if slices.Contains(selected, name) {
			cols = append(cols, i)
		}
	}
	return cols
}

func bucketHeader(cols []int) []string {
	header := []string{"bucket", "sensor_id", "period", "start_local", "covered_min"}
	for _, i := range cols {
		header = append(header, metrics[i]+"_mean", metrics[i]+"_min", metrics[i]+"_max")
	}
	return header
}

// writeBuckets emits one row per bucket with every selected metric side by side,
// so time, sensor and period are written once instead of once per metric.
func writeBuckets(writer *csv.Writer, sensorID, period string, group *[4]stats, cols []int, zone *time.Location) {
	cells := map[int64]*[4]*interval{}
	var starts []int64
	for _, i := range cols {
		for j := range group[i].buckets {
			b := &group[i].buckets[j]
			row, ok := cells[b.at]
			if !ok {
				row = &[4]*interval{}
				cells[b.at] = row
				starts = append(starts, b.at)
			}
			row[i] = b
		}
	}
	slices.Sort(starts)
	for _, at := range starts {
		var covered int64
		for _, b := range cells[at] {
			if b != nil {
				covered = max(covered, b.seconds)
			}
		}
		row := []string{"bucket", sensorID, period, time.Unix(at, 0).In(zone).Format("2006-01-02 15:04-07"), strconv.FormatInt((covered+30)/60, 10)}
		for _, i := range cols {
			b := cells[at][i]
			if b == nil || !b.seen {
				row = append(row, "", "", "")
				continue
			}
			mean := ""
			if b.seconds > 0 {
				mean = strconv.FormatFloat(b.mean, 'f', bucketDigits[i], 64)
			}
			row = append(row, mean, strconv.FormatFloat(b.lo, 'f', bucketDigits[i], 64), strconv.FormatFloat(b.hi, 'f', bucketDigits[i], 64))
		}
		writer.Write(row)
	}
}

// metricSnapshot captures compact persisted stats for saved report comparisons.
type metricSnapshot struct {
	Mean    *float64 `json:"mean,omitempty"`
	Min     *float64 `json:"min,omitempty"`
	Max     *float64 `json:"max,omitempty"`
	SD      *float64 `json:"sd,omitempty"`
	Trend   *float64 `json:"trend,omitempty"`
	Covered int64    `json:"covered"`
}

// sensorSnapshot stores compact locally calculated metrics for a sensor in a saved report.
type sensorSnapshot struct {
	ID              string                    `json:"id"`
	Mac             string                    `json:"mac"`
	Label           string                    `json:"label"`
	Focus           map[string]metricSnapshot `json:"focus"`
	Baseline        map[string]metricSnapshot `json:"baseline,omitempty"`
	OvernightMean   *float64                  `json:"overnightMean,omitempty"`
	OvernightNights int                       `json:"overnightNights,omitempty"`
	TempRange       *rangeEvaluation          `json:"tempRange,omitempty"`
	HumidityRange   *rangeEvaluation          `json:"humidityRange,omitempty"`
	EventCounts     map[string]int            `json:"eventCounts,omitempty"`
	FocusCoverage   float64                   `json:"focusCoverage"`
	BaseCoverage    float64                   `json:"baselineCoverage"`
	CoveredSeconds  int64                     `json:"coveredSeconds"`
}

// reportSnapshot is persisted alongside a saved report to power local report-to-report comparisons.
type reportSnapshot struct {
	StatsVersion   int              `json:"statsVersion"`
	DurationSecs   int64            `json:"durationSeconds"`
	RecordOnChange bool             `json:"recordOnChange"`
	Sensors        []sensorSnapshot `json:"sensors"`
	Evidence       []evidenceItem   `json:"evidence"`
}

type analysisReport struct {
	scope       analysisScope
	input       string
	coverage    []coverage
	sensors     []sensorRef
	sensorByID  map[string]sensorRef
	sensorByMAC map[string]sensorRef
	evidence    *evidenceRegistry
	snapshot    reportSnapshot
	inputBytes  int
}

var metricNameByIdx = [4]string{"temperature", "humidity", "pressure", "dewPoint"}
var metricUnitByIdx = [4]string{"C", "%", "kPa", "C"}

// report preserves the Phase 1 helper signature for existing tests.
func (s *store) report(ctx context.Context, w window, now int64, cfg db.Config, zone *time.Location) (analysisReport, error) {
	windowKey := "week"
	for k, cand := range windows {
		if cand == w {
			windowKey = k
			break
		}
	}
	sc := analysisScope{
		Start:        now - w.hours*3600,
		End:          now,
		WindowKey:    windowKey,
		Metrics:      []string{"temperature", "humidity", "pressure", "dewPoint"},
		BaselineMode: "preset",
		Timezone:     zone.String(),
		Zone:         zone,
		Objective:    "overview",
		AsOf:         now,
	}
	for _, sp := range w.spans(now) {
		if sp.period == 1 {
			sc.Baseline = append(sc.Baseline, analysisSpan{Start: sp.start, End: sp.end, Bucket: sp.bucket, Period: 1})
		}
	}
	return s.buildAnalysisReport(ctx, sc, cfg)
}

func (s *store) buildAnalysisReport(ctx context.Context, scope analysisScope, cfg db.Config) (analysisReport, error) {
	var report analysisReport
	report.scope = scope
	report.sensorByID = map[string]sensorRef{}
	report.sensorByMAC = map[string]sensorRef{}
	report.evidence = newEvidenceRegistry()

	// Use a consistent read-only SQLite snapshot for the entire calculation and
	// release it before returning so no DB transaction is ever held while contacting OpenAI.
	tx, err := s.beginReadSnapshot(ctx)
	if err != nil {
		return report, err
	}
	defer tx.Rollback()
	q := s.WithTx(tx)

	scopeSensors, err := loadScopeSensors(ctx, tx, q, scope)
	if err != nil {
		return report, err
	}
	sensorGw := scope.Gateway
	if sensorGw == "" && len(scopeSensors) > 0 {
		candidate := scopeSensors[0].Gateway
		same := candidate != ""
		for _, sn := range scopeSensors[1:] {
			if sn.Gateway != candidate {
				same = false
				break
			}
		}
		if same {
			sensorGw = candidate
		}
	}
	chosen, _, err := loadSensorSet(ctx, q, sensorGw)
	if err != nil {
		return report, err
	}
	if len(scopeSensors) == 0 {
		return report, problem{400, "No visible sensors available for analysis"}
	}
	limit := cfg.Stale
	if limit <= 0 {
		limit = 600
	}
	spans := scope.allSpans()
	earliest := scope.earliestStart()
	latest := scope.latestEnd()

	// Filter query to the selected MACs if explicit sensor selection was provided.
	var placeholders []string
	args := make([]any, 0, len(scopeSensors)+2)
	for _, sn := range scopeSensors {
		placeholders = append(placeholders, "?")
		args = append(args, sn.Mac)
	}
	args = append(args, earliest-limit, latest)
	query := `SELECT mac, measured, temperature, humidity, pressure, accel_x, accel_y, accel_z
 FROM readings WHERE mac IN (` + strings.Join(placeholders, ",") + `) AND measured > ? AND measured <= ?
 ORDER BY mac, measured, id`
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return report, err
	}
	readingsByMAC := make(map[string][]observation, len(scopeSensors))
	for rows.Next() {
		var mac string
		var obs observation
		if err := rows.Scan(&mac, &obs.Time, &obs.Temperature, &obs.Humidity, &obs.Pressure, &obs.x, &obs.y, &obs.z); err != nil {
			rows.Close()
			return report, err
		}
		readingsByMAC[mac] = append(readingsByMAC[mac], obs)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return report, err
	}
	rows.Close()
	// Snapshot read complete; release transaction early.
	_ = tx.Rollback()

	zone := scope.Zone
	if zone == nil {
		zone = time.UTC
	}
	focusSeconds := max(int64(1), scope.End-scope.Start)
	baselineSeconds := scope.baselineTotalSeconds()
	percent := func(seconds, total int64) float64 {
		if total <= 0 {
			return 0
		}
		return math.Round(1000*float64(seconds)/float64(total)) / 10
	}

	// Build header + CSV report.
	var out strings.Builder
	fmt.Fprintf(&out, "UTC end %s. Local end %s (%s). Focus %s to %s (%.1fh). ",
		clock(scope.End), localClock(scope.End, zone), zone,
		localClock(scope.Start, zone), localClock(scope.End, zone), float64(focusSeconds)/3600)
	switch {
	case scope.WindowKey == "hour" && scope.BaselineMode == "preset":
		out.WriteString("Baseline is the same UTC hour on each of the previous three days.\n")
	case len(scope.Baseline) == 0:
		out.WriteString("Baseline: none.\n")
	case len(scope.Baseline) == 1:
		fmt.Fprintf(&out, "Baseline is %s to %s (%.1fh).\n",
			localClock(scope.Baseline[0].Start, zone), localClock(scope.Baseline[0].End, zone),
			float64(baselineSeconds)/3600)
	default:
		fmt.Fprintf(&out, "Baseline spans %d matching periods totaling %.1fh.\n", len(scope.Baseline), float64(baselineSeconds)/3600)
	}
	baselineBuckets := "none"
	if len(scope.Baseline) > 0 {
		baselineBuckets = fmt.Sprintf("%dm", scope.baselineBucketSeconds()/60)
	}
	fmt.Fprintf(&out, "Buckets are UTC-aligned, start_local is local time with UTC offset: focus %dm, baseline %s. Bucket rows hold time-weighted mean, min and max per metric; a wide min-max spread means something happened inside the bucket. Time-weighted means, SD and slopes. Hold up to %ds per reading. Sharp rises/drops span at most 30 minutes. Blank = unavailable.\n",
		scope.focusBucketSeconds()/60, baselineBuckets, limit)
	if cfg.RecordOnChange {
		fmt.Fprintf(&out, "Current recording: on change, maximum interval %ds.\n", cfg.MaxIntervalSeconds)
	} else {
		fmt.Fprintf(&out, "Current fixed interval: %ds (0 keeps every reading).\n", cfg.RecordIntervalSeconds)
	}
	fmt.Fprintf(&out, "Objective: %s. Metrics: %s.\n", scope.Objective, strings.Join(scope.Metrics, ","))

	writer := csv.NewWriter(&out)
	site := scope.Site
	if scope.Gateway == "" && site == "" {
		site = cfg.Site
	}
	writer.Write([]string{"site", site})
	if scope.Question != "" {
		writer.Write([]string{"owner_question", scope.Question})
	}
	writer.Write([]string{"sensor_context", "id", "sensor", "description", "temp_min_C", "temp_max_C", "humidity_min_pct", "humidity_max_pct", "movement_expected"})
	writer.Write(append([]string{"latest", "sensor", "at_local"}, metrics...))
	writer.Write([]string{"coverage", "sensor", "focus_pct", "baseline_pct", "longest_uncovered_focus_seconds", "fresh"})
	writer.Write([]string{"comparison", "sensor", "metric", "period", "n", "mean", "min", "max", "sd", "trend_per_hour", "delta_mean", "delta_in_baseline_sd", "rise", "from_local", "to_local", "drop", "from_local", "to_local", "covered_seconds", "shift_id", "rise_id", "drop_id"})
	bucketCols := bucketColumns(scope.Metrics)
	writer.Write(bucketHeader(bucketCols))

	// Per-sensor computed artifacts for cross-sensor and evidence synthesis.
	gridStep := crossSensorGridStep(focusSeconds)
	focusGrids := map[string]sensorGrid{}
	baseGrids := map[string]sensorGrid{}
	overnights := map[string]overnightAggregate{}
	var dailyRows [][]string
	var overnightRows [][]string
	var rangeRows [][]string
	var eventRows [][]string
	var activeRefs []sensorRef

	for _, sn := range scopeSensors {
		obs := readingsByMAC[sn.Mac]
		if len(obs) == 0 {
			continue
		}
		var data sensorReport
		data.lastEnd = scope.Start
		for i := range obs {
			if i > 0 {
				prev := obs[i-1]
				data.include(prev.point, min(obs[i].Time, prev.Time+limit), spans)
			}
		}
		latest := obs[len(obs)-1]
		data.include(latest.point, min(scope.End, latest.Time+limit), spans)

		f, b := data.group[0][0], data.group[1][0]
		if !f.seen && !b.seen {
			continue
		}

		sid := fmt.Sprintf("s%d", len(activeRefs)+1)
		ref := makeSensorRef(sid, sn, chosen.role(sn.Mac))
		ref.Ownership = sn.Ownership
		activeRefs = append(activeRefs, ref)
		report.sensorByID[sid] = ref
		report.sensorByMAC[sn.Mac] = ref

		// Write sensor metadata context row.
		fmtOptFloat := func(p *float64) string {
			if p == nil {
				return ""
			}
			return strconv.FormatFloat(*p, 'f', 1, 64)
		}
		fmtOptBool := func(p *bool) string {
			if p == nil {
				return "unknown"
			}
			return strconv.FormatBool(*p)
		}
		writer.Write([]string{
			"sensor_context", ref.ID, ref.Label, ref.Description,
			fmtOptFloat(ref.TempMin), fmtOptFloat(ref.TempMax),
			fmtOptFloat(ref.HumidityMin), fmtOptFloat(ref.HumidityMax),
			fmtOptBool(ref.MovementExpected),
		})

		cov := coverage{
			Sensor:     ref.Label,
			Focus:      percent(f.seconds, focusSeconds),
			Baseline:   percent(b.seconds, baselineSeconds),
			LongestGap: max(data.longestGap, scope.End-data.lastEnd),
			Fresh:      scope.End-latest.Time <= cfg.Stale && latest.Time <= scope.End,
		}
		report.coverage = append(report.coverage, cov)
		writer.Write([]string{"coverage", ref.Label, number(cov.Focus), number(cov.Baseline), strconv.FormatInt(cov.LongestGap, 10), strconv.FormatBool(cov.Fresh)})
		if cov.Fresh {
			row := []string{"latest", ref.Label, localClock(latest.Time, zone)}
			for _, v := range latest.values() {
				row = append(row, number(v))
			}
			writer.Write(row)
		}

		snap := sensorSnapshot{
			ID:             ref.ID,
			Mac:            ref.Mac,
			Label:          ref.Label,
			Focus:          map[string]metricSnapshot{},
			Baseline:       map[string]metricSnapshot{},
			EventCounts:    map[string]int{},
			FocusCoverage:  cov.Focus,
			BaseCoverage:   cov.Baseline,
			CoveredSeconds: f.seconds,
		}

		var focusIDs [4]changeIDs
		for i := range 4 {
			fs, bs := data.group[0][i], data.group[1][i]
			if fs.seconds > 0 && bs.seconds > 0 {
				diff := round2(fs.mean - bs.mean)
				var cmpS, cmpE *int64
				if len(scope.Baseline) == 1 {
					cs, ce := scope.Baseline[0].Start, scope.Baseline[0].End
					cmpS, cmpE = &cs, &ce
				}
				focusIDs[i].shift = report.evidence.addInline(evidenceItem{
					Kind:         "metric_shift",
					Sensors:      []string{ref.ID},
					SensorMACs:   []string{ref.Mac},
					Metric:       metricNameByIdx[i],
					Start:        scope.Start,
					End:          scope.End,
					CompareStart: cmpS,
					CompareEnd:   cmpE,
					Value:        diff,
					Unit:         metricUnitByIdx[i],
					Summary:      fmt.Sprintf("%s %s focus %.2f vs baseline %.2f (delta %+.2f %s)", ref.ID, metricNameByIdx[i], fs.mean, bs.mean, diff, metricUnitByIdx[i]),
				})
			}
			sharp := func(c change, verb string) string {
				if c.amount == 0 {
					return ""
				}
				m := c.end
				return report.evidence.addInline(evidenceItem{
					Kind:       "sharp_change",
					Sensors:    []string{ref.ID},
					SensorMACs: []string{ref.Mac},
					Metric:     metricNameByIdx[i],
					Start:      c.start,
					End:        c.end,
					Marker:     &m,
					Value:      round2(c.amount),
					Unit:       metricUnitByIdx[i],
					Summary:    fmt.Sprintf("%s %s %s %+.2f %s from %s to %s", ref.ID, metricNameByIdx[i], verb, c.amount, metricUnitByIdx[i], localClock(c.start, zone), localClock(c.end, zone)),
				})
			}
			focusIDs[i].rise = sharp(fs.rise, "rose")
			focusIDs[i].drop = sharp(fs.drop, "dropped")
		}

		for period, pName := range []string{"focus", "baseline"} {
			for i, metric := range metrics {
				st := &data.group[period][i]
				var ids changeIDs
				if period == 0 {
					ids = focusIDs[i]
				}
				st.write(writer, ref.Label, metric, pName, &data.group[1][i], zone, ids)
				if st.seen {
					ms := metricSnapshot{Covered: st.seconds}
					if st.seconds > 0 {
						m := round2(st.mean)
						sd := round2(math.Sqrt(max(0, st.m2/float64(st.seconds))))
						ms.Mean, ms.SD = &m, &sd
						if st.varianceT > 0 && st.n >= 2 {
							tr := round2(st.covariance / st.varianceT * 3600)
							ms.Trend = &tr
						}
					}
					lo, hi := round2(st.lo), round2(st.hi)
					ms.Min, ms.Max = &lo, &hi
					if period == 0 {
						snap.Focus[metricNameByIdx[i]] = ms
					} else {
						snap.Baseline[metricNameByIdx[i]] = ms
					}
				}
			}
			writeBuckets(writer, ref.ID, pName, &data.group[period], bucketCols, zone)
		}

		// Build supported segments for focus and baseline.
		focusSegs := buildSegments(obs, scope.Start, scope.End, scope.End, limit)
		var baseSegs []supportedSegment
		for _, bsp := range scope.Baseline {
			baseSegs = append(baseSegs, buildSegments(obs, bsp.Start, bsp.End, scope.End, limit)...)
		}

		// Build aligned grids for cross-sensor comparisons.
		focusGrids[ref.Mac] = buildAlignedGrid(focusSegs, scope.Start, scope.End, gridStep)
		if len(scope.Baseline) == 1 {
			bDur := scope.Baseline[0].End - scope.Baseline[0].Start
			baseGrids[ref.Mac] = buildAlignedGrid(baseSegs, scope.Baseline[0].Start, scope.Baseline[0].End, crossSensorGridStep(bDur))
		}

		// Daily & nighttime summaries (Phase 2.3).
		if focusSeconds >= 6*3600 {
			days, nightAgg := computeDailyAndOvernight(focusSegs, scope.Start, scope.End, ref, zone)
			overnights[ref.Mac] = nightAgg
			if nightAgg.MeanChange != nil {
				snap.OvernightMean = nightAgg.MeanChange
				snap.OvernightNights = nightAgg.Qualifying
			}
			// Keep daily summary compact for long ranges (at most 14 most recent days).
			displayDays := days
			if len(displayDays) > 14 {
				displayDays = displayDays[len(displayDays)-14:]
			}
			for _, d := range displayDays {
				var eid string
				if d.TempMean != nil {
					eid = report.evidence.addInline(evidenceItem{
						Kind:       "daily",
						Sensors:    []string{ref.ID},
						SensorMACs: []string{ref.Mac},
						Metric:     "temperature",
						Start:      d.DayStart,
						End:        d.DayEnd,
						Value:      *d.TempMean,
						Unit:       "C",
						Summary:    fmt.Sprintf("%s daily summary %s (temperature mean %.2f C, %.1f%% coverage)", ref.ID, d.Date, *d.TempMean, d.CoveragePct),
					})
				}
				dailyRows = append(dailyRows, []string{
					"daily", ref.ID, eid, d.Date,
					fmtOptPtr(d.TempMean), fmtOptPtr(d.TempMin), fmtOptPtr(d.TempMax),
					fmtOptPtr(d.DaytimeTempMean), fmtOptPtr(d.NighttimeTempMean),
					fmtOptPtr(d.HumidityMean), fmtOptPtr(d.DewPointMean),
					fmtOptPtr(d.PressureChange), strconv.FormatFloat(d.CoveragePct, 'f', 1, 64),
					strconv.FormatFloat(d.TempOutsideMins, 'f', 1, 64),
					strconv.FormatFloat(d.HumidityOutsideMins, 'f', 1, 64),
				})
			}
			if nightAgg.TotalEvaluated > 0 {
				var repNight *overnightSummary
				for i := len(nightAgg.Nights) - 1; i >= 0; i-- {
					if nightAgg.Nights[i].Qualifying {
						n := nightAgg.Nights[i]
						repNight = &n
						break
					}
				}
				var eid string
				if repNight != nil && nightAgg.MeanChange != nil {
					m := repNight.LowestTempAt
					var mp *int64
					if m > 0 {
						mp = &m
					}
					eid = report.evidence.addInline(evidenceItem{
						Kind:        "overnight_cooling",
						Sensors:     []string{ref.ID},
						SensorMACs:  []string{ref.Mac},
						Metric:      "temperature",
						Start:       repNight.NightStart,
						End:         repNight.NightEnd,
						Marker:      mp,
						Value:       *nightAgg.MeanChange,
						Unit:        "C",
						Occurrences: nightAgg.Qualifying,
						Summary:     fmt.Sprintf("%s overnight temp change mean %+.2f C (%d/%d qualifying nights; latest %s)", ref.ID, *nightAgg.MeanChange, nightAgg.Qualifying, nightAgg.TotalEvaluated, repNight.Date),
					})
				}
				overnightRows = append(overnightRows, []string{
					"overnight_summary", ref.ID, eid,
					strconv.Itoa(nightAgg.Qualifying), strconv.Itoa(nightAgg.TotalEvaluated),
					fmtOptPtr(nightAgg.MeanChange), fmtOptPtr(nightAgg.MedianChange), fmtOptPtr(nightAgg.MeanRatePerHr),
				})
				displayNights := nightAgg.Nights
				if len(displayNights) > 10 {
					displayNights = displayNights[len(displayNights)-10:]
				}
				for _, n := range displayNights {
					var eid string
					if n.TempChange != nil {
						var mp *int64
						if n.LowestTempAt > 0 {
							m := n.LowestTempAt
							mp = &m
						}
						eid = report.evidence.addInline(evidenceItem{
							Kind:       "overnight",
							Sensors:    []string{ref.ID},
							SensorMACs: []string{ref.Mac},
							Metric:     "temperature",
							Start:      n.NightStart,
							End:        n.NightEnd,
							Marker:     mp,
							Value:      *n.TempChange,
							Unit:       "C",
							Summary:    fmt.Sprintf("%s night of %s temperature change %+.2f C", ref.ID, n.Date, *n.TempChange),
						})
					}
					overnightRows = append(overnightRows, []string{
						"overnight", ref.ID, eid, n.Date,
						fmtOptPtr(n.EveningTemp), fmtOptPtr(n.MorningTemp), fmtOptPtr(n.TempChange),
						fmtOptPtr(n.RatePerHour), fmtOptPtr(n.HumidityChange), fmtOptPtr(n.DewPointChange),
						fmtOptPtr(n.LowestTemp), strconv.FormatFloat(n.CoveragePct, 'f', 1, 64),
						strconv.FormatBool(n.Qualifying), n.IncompleteReason,
					})
				}
			}
		}

		// Expected environmental ranges (Phase 2.4).
		for _, spec := range []struct {
			metric string
			lo, hi *float64
		}{
			{"temperature", ref.TempMin, ref.TempMax},
			{"humidity", ref.HumidityMin, ref.HumidityMax},
		} {
			fEval := evaluateExpectedRange(focusSegs, focusSeconds, spec.metric, spec.lo, spec.hi, zone)
			if fEval == nil {
				continue
			}
			if spec.metric == "temperature" {
				snap.TempRange = fEval
			} else {
				snap.HumidityRange = fEval
			}
			bEval := evaluateExpectedRange(baseSegs, baselineSeconds, spec.metric, spec.lo, spec.hi, zone)
			var eid string
			if fEval.BelowSeconds+fEval.AboveSeconds > 0 {
				var mp *int64
				if fEval.LargestExcursionAt > 0 {
					m := fEval.LargestExcursionAt
					mp = &m
				}
				unit := "C"
				if spec.metric == "humidity" {
					unit = "%"
				}
				eid = report.evidence.addInline(evidenceItem{
					Kind:        "threshold_excursion",
					Sensors:     []string{ref.ID},
					SensorMACs:  []string{ref.Mac},
					Metric:      spec.metric,
					Start:       scope.Start,
					End:         scope.End,
					Marker:      mp,
					Value:       fEval.PctOutsideCovered,
					Unit:        "%_time",
					Occurrences: fEval.ExcursionCount,
					Summary:     fmt.Sprintf("%s %s outside owner range %.1f%% of covered time (%.1f%% below, %.1f%% above; %d excursions, peak %.1f %s beyond limit)", ref.ID, spec.metric, fEval.PctOutsideCovered, fEval.belowPct(), fEval.abovePct(), fEval.ExcursionCount, fEval.LargestExcursionAmount, unit),
				})
			}
			var baseOutsidePct, baseBelowPct, baseAbovePct string
			if bEval != nil && bEval.coveredSeconds() > 0 {
				baseOutsidePct = strconv.FormatFloat(bEval.PctOutsideCovered, 'f', 1, 64)
				baseBelowPct = strconv.FormatFloat(bEval.belowPct(), 'f', 1, 64)
				baseAbovePct = strconv.FormatFloat(bEval.abovePct(), 'f', 1, 64)
			}
			typHour := ""
			if fEval.TypicalHour != nil {
				typHour = fmt.Sprintf("%02d:00", *fEval.TypicalHour)
			}
			rangeRows = append(rangeRows, []string{
				"expected_range", ref.ID, eid, spec.metric,
				fmtOptFloat(spec.lo), fmtOptFloat(spec.hi),
				strconv.FormatFloat(float64(fEval.BelowSeconds)/60, 'f', 1, 64),
				strconv.FormatFloat(float64(fEval.WithinSeconds)/60, 'f', 1, 64),
				strconv.FormatFloat(float64(fEval.AboveSeconds)/60, 'f', 1, 64),
				strconv.FormatFloat(float64(fEval.UncoveredSeconds)/60, 'f', 1, 64),
				strconv.FormatFloat(fEval.PctOutsideCovered, 'f', 1, 64),
				strconv.FormatFloat(fEval.belowPct(), 'f', 1, 64),
				strconv.FormatFloat(fEval.abovePct(), 'f', 1, 64),
				strconv.Itoa(fEval.ExcursionCount),
				strconv.FormatFloat(float64(fEval.LongestExcursionSeconds)/60, 'f', 1, 64),
				strconv.FormatFloat(fEval.LargestExcursionAmount, 'f', 2, 64),
				typHour, fmtOptPtr(fEval.AvgRecoveryMinutes),
				baseOutsidePct, baseBelowPct, baseAbovePct,
			})
		}

		// Shared Explore event integration + recovery calculations (Phase 2.6).
		focusEvents := detectSensorEvents(obs, scope.Start, scope.End, scope.End, limit, 0)
		var baseEvents []detectedEvent
		for _, bsp := range scope.Baseline {
			baseEvents = append(baseEvents, detectSensorEvents(obs, bsp.Start, bsp.End, scope.End, limit, 1)...)
		}
		evSummaries := summarizeEvents(focusEvents, baseEvents, f.seconds, b.seconds, zone)
		for _, es := range evSummaries {
			snap.EventCounts[es.Kind] = es.FocusCount
			var eid string
			if es.Largest != nil {
				m := es.Largest.Time
				metric := "temperature"
				unit := "C"
				switch es.Kind {
				case "humidity":
					metric, unit = "humidity", "pp"
				case "motion":
					metric, unit = "acceleration", "g"
				case "rotation":
					metric, unit = "acceleration", "deg"
				case "gap":
					metric, unit = "temperature", "s"
				}
				eid = report.evidence.addInline(evidenceItem{
					Kind:        "event",
					Sensors:     []string{ref.ID},
					SensorMACs:  []string{ref.Mac},
					Metric:      metric,
					Start:       es.Largest.Start,
					End:         es.Largest.Time,
					Marker:      &m,
					Value:       round2(es.Largest.Amount),
					Unit:        unit,
					Occurrences: es.FocusCount,
					Summary:     fmt.Sprintf("%s %s event (%d in focus; largest %.2f %s at %s)", ref.ID, es.Kind, es.FocusCount, es.Largest.Amount, unit, localClock(es.Largest.Time, zone)),
				})
			}
			typHour := ""
			if es.TypicalHour != nil {
				typHour = fmt.Sprintf("%02d:00", *es.TypicalHour)
			}
			largestAt := ""
			largestAmt := ""
			largestRec := ""
			if es.Largest != nil {
				largestAt = localClock(es.Largest.Time, zone)
				largestAmt = strconv.FormatFloat(es.Largest.Amount, 'f', 2, 64)
				largestRec = fmtOptPtr(es.Largest.RecoveryMinutes)
			}
			eventRows = append(eventRows, []string{
				"event_summary", ref.ID, eid, es.Kind,
				strconv.Itoa(es.FocusCount), strconv.Itoa(es.BaselineCount),
				strconv.FormatFloat(es.FocusPerDay, 'f', 1, 64), fmtOptPtr(es.BaselinePerDay),
				strconv.Itoa(es.AffectedDays), typHour,
				strconv.FormatFloat(es.MedianMagnitude, 'f', 2, 64),
				largestAmt, largestAt, largestRec, fmtOptPtr(es.TypicalRecoveryMinutes),
				strconv.Itoa(es.MovementFollowedEnvCnt),
			})
		}

		// Register coverage gap evidence if a major gap occurred in focus.
		if cov.LongestGap > limit*3 {
			report.evidence.add(evidenceItem{
				Kind:       "coverage_gap",
				Sensors:    []string{ref.ID},
				SensorMACs: []string{ref.Mac},
				Metric:     "temperature",
				Start:      scope.Start,
				End:        scope.End,
				Value:      float64(cov.LongestGap),
				Unit:       "s",
				Summary:    fmt.Sprintf("%s longest uncovered focus gap %ds (focus coverage %.1f%%)", ref.ID, cov.LongestGap, cov.Focus),
			})
		}

		report.snapshot.Sensors = append(report.snapshot.Sensors, snap)
	}

	if len(report.coverage) == 0 {
		return report, problem{400, "No readings for this time range"}
	}
	report.sensors = activeRefs

	// Write Phase 2 sections cleanly into the report payload.
	if len(dailyRows) > 0 {
		writer.Write([]string{"daily", "sensor_id", "evidence_id", "date", "temp_mean_C", "temp_min_C", "temp_max_C", "daytime_temp_C", "nighttime_temp_C", "humidity_mean_pct", "dew_point_mean_C", "pressure_change_kPa", "coverage_pct", "temp_outside_min", "humidity_outside_min"})
		for _, r := range dailyRows {
			writer.Write(r)
		}
	}
	if len(overnightRows) > 0 {
		writer.Write([]string{"overnight_summary", "sensor_id", "evidence_id", "qualifying_nights", "evaluated_nights", "mean_change_C", "median_change_C", "mean_rate_C_per_h"})
		writer.Write([]string{"overnight", "sensor_id", "evidence_id", "night_date", "evening_C", "morning_C", "change_C", "rate_C_per_h", "humidity_change_pp", "dew_point_change_C", "lowest_C", "coverage_pct", "qualifying", "note"})
		for _, r := range overnightRows {
			writer.Write(r)
		}
	}
	if len(rangeRows) > 0 {
		writer.Write([]string{"expected_range", "sensor_id", "evidence_id", "metric", "min", "max", "below_min", "within_min", "above_min", "uncovered_min", "pct_outside_covered", "pct_below_covered", "pct_above_covered", "excursions", "longest_excursion_min", "largest_excursion", "typical_hour", "avg_recovery_min", "baseline_pct_outside", "baseline_pct_below", "baseline_pct_above"})
		for _, r := range rangeRows {
			writer.Write(r)
		}
	}
	if len(eventRows) > 0 {
		writer.Write([]string{"event_summary", "sensor_id", "evidence_id", "kind", "focus_count", "baseline_count", "focus_per_day", "baseline_per_day", "affected_days", "typical_hour", "median_magnitude", "largest_amount", "largest_at_local", "largest_recovery_min", "typical_recovery_min", "after_movement_count"})
		for _, r := range eventRows {
			writer.Write(r)
		}
	}

	// Cross-sensor comparisons (Phase 2.5).
	pairs, totalPairs := computeCrossSensorPairs(activeRefs, focusGrids, baseGrids, overnights, focusSeconds, len(scope.Sensors) > 0, 16)
	if len(pairs) > 0 {
		writer.Write([]string{"cross_sensor_meta", "shown_pairs", strconv.Itoa(len(pairs)), "total_pairs", strconv.Itoa(totalPairs)})
		writer.Write([]string{"cross_sensor", "evidence_id", "sensor_a", "sensor_b", "metric", "mean_diff_a_minus_b", "diff_sd", "baseline_mean_diff", "overnight_diff_C", "shared_nights", "correlation", "change_correlation", "lag_minutes_b_after_a", "lag_correlation", "overlap_pct"})
		for _, p := range pairs {
			unit := "C"
			if p.Metric == "humidity" {
				unit = "pp"
			}
			eid := report.evidence.addInline(evidenceItem{
				Kind:       "cross_sensor",
				Sensors:    []string{p.SensorA, p.SensorB},
				SensorMACs: []string{p.MacA, p.MacB},
				Metric:     p.Metric,
				Start:      scope.Start,
				End:        scope.End,
				Value:      p.MeanDiff,
				Unit:       unit,
				Summary:    fmt.Sprintf("%s minus %s %s mean diff %+.2f %s (overlap %.1f%%)", p.SensorA, p.SensorB, p.Metric, p.MeanDiff, unit, p.OverlapPct),
			})
			lagMin := ""
			if p.BestLagMinutes != nil {
				lagMin = strconv.Itoa(*p.BestLagMinutes)
			}
			writer.Write([]string{
				"cross_sensor", eid, p.SensorA, p.SensorB, p.Metric,
				strconv.FormatFloat(p.MeanDiff, 'f', 2, 64),
				strconv.FormatFloat(p.DiffSD, 'f', 2, 64),
				fmtOptPtr(p.BaselineMeanDiff),
				fmtOptPtr(p.OvernightDiffChange),
				strconv.Itoa(p.OvernightSharedNights),
				fmtOptPtr(p.Correlation),
				fmtOptPtr(p.ChangeCorrelation),
				lagMin, fmtOptPtr(p.BestLagCorrelation),
				strconv.FormatFloat(p.OverlapPct, 'f', 1, 64),
			})
		}
	}

	// Write compact evidence index so the AI can accurately cite evidence_ids.
	if slices.ContainsFunc(report.evidence.items, func(ev evidenceItem) bool { return !ev.inline }) {
		writer.Write([]string{"evidence_index", "id", "kind", "sensors", "metric", "summary"})
		for _, ev := range report.evidence.items {
			if !ev.inline {
				writer.Write([]string{"evidence_index", ev.ID, ev.Kind, strings.Join(ev.Sensors, "+"), ev.Metric, ev.Summary})
			}
		}
	}

	writer.Flush()
	report.input = out.String()
	report.inputBytes = len(report.input)
	report.snapshot.StatsVersion = statsVersion
	report.snapshot.DurationSecs = focusSeconds
	report.snapshot.RecordOnChange = cfg.RecordOnChange
	report.snapshot.Evidence = report.evidence.items
	return report, writer.Error()
}

func fmtOptPtr(p *float64) string {
	if p == nil {
		return ""
	}
	return strconv.FormatFloat(*p, 'f', 2, 64)
}
