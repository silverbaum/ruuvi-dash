// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/csv"
	"fmt"
	"math"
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

func (r *sensorReport) include(p point, until int64, spans []span) {
	values := p.values()
	for _, part := range spans {
		start, end := max(p.Time, part.start), min(until, part.end)
		observed := p.Time > part.start && p.Time <= part.end
		if end <= start && !observed {
			continue
		}
		if part.period == 0 {
			r.longestGap = max(r.longestGap, start-r.lastEnd)
			r.lastEnd = end
		}
		for i, v := range values {
			if !math.IsNaN(v) {
				r.group[part.period][i].track(moment{p.Time, v}, start, end, part.bucket, observed)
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

func (s *stats) write(writer *csv.Writer, label, metric, period string, baseline *stats, zone *time.Location) {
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
	writer.Write(append(row, strconv.FormatInt(s.seconds, 10)))
	for _, b := range s.buckets {
		writer.Write([]string{"bucket", label, metric, period, clock(b.at), b.average(), number(b.lo), number(b.hi), strconv.FormatInt(b.seconds, 10), localClock(b.at, zone)})
	}
}

type analysisReport struct {
	input    string
	coverage []coverage
}

func (s *store) report(ctx context.Context, w window, now int64, cfg db.Config, zone *time.Location) (analysisReport, error) {
	var report analysisReport
	spans := w.spans(now)
	limit := cfg.Stale
	if limit == 0 {
		limit = 600
	}
	rows, err := s.QueryContext(ctx, `SELECT mac,name,measured,temperature,humidity,pressure FROM readings JOIN sensors USING(mac)
 WHERE NOT hidden AND measured>? AND measured<=? ORDER BY mac,measured,id`, spans[0].start-limit, now)
	if err != nil {
		return report, err
	}
	defer rows.Close()
	var out strings.Builder
	fmt.Fprintf(&out, "UTC end %s. Local end %s (%s). Focus last %dh. ", clock(now), localClock(now, zone), zone, w.hours)
	baselineSeconds := (w.lookback - w.hours) * 3600
	if w.hours == 1 {
		baselineSeconds = 3 * 3600
		out.WriteString("Baseline is the same UTC hour on each of the previous three days.\n")
	} else {
		fmt.Fprintf(&out, "Baseline is the %dh immediately before the focus.\n", w.lookback-w.hours)
	}
	fmt.Fprintf(&out, "UTC buckets: focus %dm, baseline %dm. Time-weighted means, SD and slopes. Hold up to %ds per reading. Sharp rises/drops span at most 30 minutes. Blank = unavailable.\n", w.focusMinutes, w.baselineMinutes, limit)
	if cfg.RecordOnChange {
		fmt.Fprintf(&out, "Current recording: on change, maximum interval %ds.\n", cfg.MaxIntervalSeconds)
	} else {
		fmt.Fprintf(&out, "Current fixed interval: %ds (0 keeps every reading).\n", cfg.RecordIntervalSeconds)
	}
	writer := csv.NewWriter(&out)
	writer.Write([]string{"site", cfg.Site})
	writer.Write(append([]string{"latest", "sensor", "at_local"}, metrics...))
	writer.Write([]string{"coverage", "sensor", "focus_pct", "baseline_pct", "longest_uncovered_focus_seconds", "fresh"})
	writer.Write([]string{"comparison", "sensor", "metric", "period", "n", "mean", "min", "max", "sd", "trend_per_hour", "delta_mean", "delta_in_baseline_sd", "rise", "from_local", "to_local", "drop", "from_local", "to_local", "covered_seconds"})
	writer.Write([]string{"bucket", "sensor", "metric", "period", "start_utc", "mean", "min", "max", "covered_seconds", "start_local"})
	var current, label string
	var latest point
	var data sensorReport
	focusSeconds := w.hours * 3600
	percent := func(seconds, total int64) float64 { return math.Round(1000*float64(seconds)/float64(total)) / 10 }
	flush := func() {
		if current == "" {
			return
		}
		data.include(latest, min(now, latest.Time+limit), spans)
		f, b := data.group[0][0], data.group[1][0]
		if !f.seen && !b.seen {
			return
		}
		c := coverage{Sensor: label, Focus: percent(f.seconds, focusSeconds), Baseline: percent(b.seconds, baselineSeconds),
			LongestGap: max(data.longestGap, now-data.lastEnd), Fresh: now-latest.Time <= cfg.Stale}
		report.coverage = append(report.coverage, c)
		writer.Write([]string{"coverage", label, number(c.Focus), number(c.Baseline), strconv.FormatInt(c.LongestGap, 10), strconv.FormatBool(c.Fresh)})
		if c.Fresh {
			row := []string{"latest", label, localClock(latest.Time, zone)}
			for _, v := range latest.values() {
				row = append(row, number(v))
			}
			writer.Write(row)
		}
		for period, name := range []string{"focus", "baseline"} {
			for i, metric := range metrics {
				data.group[period][i].write(writer, label, metric, name, &data.group[1][i], zone)
			}
		}
	}
	for rows.Next() {
		var p point
		var id, name string
		if err := rows.Scan(&id, &name, &p.Time, &p.Temperature, &p.Humidity, &p.Pressure); err != nil {
			return report, err
		}
		if id != current {
			flush()
			current = id
			label = strings.TrimSpace(name + " [" + id + "]")
			data = sensorReport{lastEnd: now - focusSeconds}
		} else {
			data.include(latest, min(p.Time, latest.Time+limit), spans)
		}
		latest = p
	}
	if err = rows.Err(); err != nil {
		return report, err
	}
	flush()
	if len(report.coverage) == 0 {
		return report, problem{400, "No readings for this time range"}
	}
	writer.Flush()
	report.input = out.String()
	return report, writer.Error()
}
