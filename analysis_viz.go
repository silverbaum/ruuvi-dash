// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/silverbaum/ruuvi-dash/internal/db"
)

type vizRequest struct {
	Type            string   `json:"type"`
	Metric          string   `json:"metric"`
	SecondaryMetric string   `json:"secondaryMetric"`
	Mode            string   `json:"mode"`
	Sensors         []string `json:"sensors"`
	Start           int64    `json:"start"`
	End             int64    `json:"end"`
	CompareMode     string   `json:"compareMode"`
	CompareStart    *int64   `json:"compareStart"`
	CompareEnd      *int64   `json:"compareEnd"`
	Timezone        string   `json:"timezone"`
	Highlight       string   `json:"highlight"`
	HighlightStart  *int64   `json:"highlightStart"`
	HighlightEnd    *int64   `json:"highlightEnd"`
	ReportID        string   `json:"reportId"`
	Gateway         *int64   `json:"gateway"`
}

type vizSensorMeta struct {
	Mac         string   `json:"mac"`
	Name        string   `json:"name"`
	Label       string   `json:"label"`
	Position    int64    `json:"position"`
	TempMin     *float64 `json:"tempMin,omitempty"`
	TempMax     *float64 `json:"tempMax,omitempty"`
	HumidityMin *float64 `json:"humidityMin,omitempty"`
	HumidityMax *float64 `json:"humidityMax,omitempty"`
}

type vizResponse struct {
	Type            string          `json:"type"`
	Metric          string          `json:"metric"`
	SecondaryMetric string          `json:"secondaryMetric,omitempty"`
	Mode            string          `json:"mode,omitempty"`
	Unit            string          `json:"unit"`
	SecondaryUnit   string          `json:"secondaryUnit,omitempty"`
	Timezone        string          `json:"timezone"`
	Start           int64           `json:"start"`
	End             int64           `json:"end"`
	Highlight       string          `json:"highlight,omitempty"`
	HighlightStart  *int64          `json:"highlightStart,omitempty"`
	HighlightEnd    *int64          `json:"highlightEnd,omitempty"`
	Sensors         []vizSensorMeta `json:"sensors"`
	Expired         bool            `json:"expired"`
	Note            string          `json:"note,omitempty"`
	Data            any             `json:"data"`
}

func vizMetricUnit(m string) string {
	switch m {
	case "temperature", "dewPoint":
		return "°C"
	case "humidity":
		return "%"
	case "pressure":
		return "kPa"
	case "acceleration":
		return "g"
	default:
		return ""
	}
}

func obsMetricVal(obs observation, metric string) (float64, bool) {
	switch metric {
	case "temperature":
		return obs.Temperature, true
	case "humidity":
		return obs.Humidity, true
	case "pressure":
		return obs.Pressure, true
	case "dewPoint":
		v := obs.values()[3]
		return v, !math.IsNaN(v) && !math.IsInf(v, 0)
	case "acceleration":
		if !obs.complete() {
			return 0, false
		}
		return obs.frame().norm(), true
	default:
		return 0, false
	}
}

func (a *app) visualizationHandler(w http.ResponseWriter, r *http.Request) error {
	var req vizRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	if req.Gateway == nil && strings.TrimSpace(r.URL.Query().Get("gateway")) != "" {
		id, err := parseOptionalGatewayID(r.URL.Query().Get("gateway"))
		if err != nil {
			if a.session(r) != "" {
				return err
			}
			var invalid int64 = -1
			req.Gateway = &invalid
		} else {
			req.Gateway = id
		}
	}
	isAdmin := a.session(r) != ""
	var gwMac string
	var report *analysisScope
	gwOK := true
	// Saved-report visualizations always require admin auth and report visibility check.
	if req.ReportID != "" {
		if !isAdmin {
			return unauthorized
		}
		rep, err := a.getVisibleReport(r.Context(), req.ReportID)
		if err != nil {
			return err
		}
		gwMac = rep.Scope.Gateway
		if req.Gateway != nil {
			gw, err := a.resolveGatewayID(r.Context(), req.Gateway, isAdmin)
			if err != nil {
				return err
			}
			if gw.mac != gwMac {
				return problem{404, "Analysis report not found"}
			}
		}
		// Readings outside the report may come from another site if a sensor has moved.
		if !rep.Scope.covers(req.Start, req.End) {
			return outsideReport
		}
		report = &rep.Scope
	} else {
		gw, err := a.resolveGatewayID(r.Context(), req.Gateway, isAdmin)
		if err != nil {
			return err
		}
		gwMac = gw.mac
		gwOK = gw.ok
	}
	// Expected-range visualizations expose admin-configured thresholds.
	if req.Type == "range_distribution" && !isAdmin {
		return unauthorized
	}
	if !allowedVizTypes[req.Type] {
		return problem{400, "Unsupported visualization type"}
	}
	if req.Metric == "" {
		req.Metric = "temperature"
	}
	if !allowedAnalysisMetrics[req.Metric] {
		return problem{400, "Invalid visualization metric"}
	}
	if req.SecondaryMetric != "" && !allowedAnalysisMetrics[req.SecondaryMetric] {
		return problem{400, "Invalid secondary metric"}
	}
	if !allowedHighlights[req.Highlight] {
		return problem{400, "Invalid highlight mode"}
	}
	tzName, zone, err := parseTimezone(req.Timezone)
	if err != nil {
		return err
	}
	if req.Start < 0 || req.End <= req.Start || req.End-req.Start > 366*86400 {
		return problem{400, "Choose a range up to 366 days"}
	}
	res, err := a.computeVisualization(r.Context(), req, report, gwMac, gwOK, tzName, zone, isAdmin)
	if err != nil {
		return err
	}
	return respond(w, res)
}

var outsideReport = problem{400, "Choose a range within the report"}

// computeVisualization reads nothing outside the saved report when one is given.
func (s *store) computeVisualization(ctx context.Context, req vizRequest, report *analysisScope, gwMac string, gwOK bool, tzName string, zone *time.Location, isAdmin bool) (vizResponse, error) {
	tx, err := s.beginReadSnapshot(ctx)
	if err != nil {
		return vizResponse{}, err
	}
	defer tx.Rollback()
	q := s.WithTx(tx)
	cfg, err := q.Settings(ctx)
	if err != nil {
		return vizResponse{}, err
	}
	validSensors, err := validateSensorIDList(req.Sensors)
	if err != nil {
		return vizResponse{}, err
	}
	sc := analysisScope{
		Start:        req.Start,
		End:          req.End,
		Sensors:      validSensors,
		Timezone:     tzName,
		Zone:         zone,
		BaselineMode: req.CompareMode,
		AsOf:         max(req.End, time.Now().Unix()),
		Gateway:      gwMac,
		ReportID:     req.ReportID,
	}
	if sc.BaselineMode == "" {
		sc.BaselineMode = "previous"
	}
	var cStart, cEnd int64
	if req.CompareStart != nil {
		cStart = *req.CompareStart
	}
	if req.CompareEnd != nil {
		cEnd = *req.CompareEnd
	}
	if allowedCompareModes[sc.BaselineMode] && sc.BaselineMode != "preset" {
		if spans, err := buildBaselineSpans(sc, sc.BaselineMode, cStart, cEnd); err == nil {
			sc.Baseline = spans
		}
	} else if sc.BaselineMode == "preset" {
		dur := req.End - req.Start
		if dur <= 3600 {
			for day := int64(3); day > 0; day-- {
				if req.Start-day*86400 >= 0 {
					sc.Baseline = append(sc.Baseline, analysisSpan{Start: req.Start - day*86400, End: req.End - day*86400, Period: 1})
				}
			}
		} else {
			if req.Start-dur >= 0 {
				sc.Baseline = []analysisSpan{{Start: req.Start - dur, End: req.Start, Period: 1}}
			}
		}
		for i := range sc.Baseline {
			sc.Baseline[i].Bucket = sc.baselineBucketSeconds()
		}
	}

	var earliest int64
	if report != nil {
		earliest = report.earliestStart()
		outside := func(sp analysisSpan) bool { return !report.covers(sp.Start, sp.End) }
		if req.CompareMode != "" && slices.ContainsFunc(sc.Baseline, outside) {
			return vizResponse{}, outsideReport
		}
		sc.Baseline = slices.DeleteFunc(sc.Baseline, outside)
	}

	// For baseline_band, ensure we fetch enough historical days (up to 14 prior days) for percentile bands.
	fetchStart := sc.earliestStart()
	if req.Type == "baseline_band" {
		dur := req.End - req.Start
		histLookback := int64(14 * 86400)
		if dur > 86400 {
			histLookback = min(int64(90*86400), dur*5)
		}
		if req.Start-histLookback < fetchStart {
			fetchStart = max(earliest, req.Start-histLookback)
		}
	}

	var scopeSensors []db.Sensor
	if !gwOK {
		if len(sc.Sensors) > 0 {
			return vizResponse{}, problem{400, "Selected sensor is unavailable or hidden"}
		}
	} else {
		scopeSensors, err = loadScopeSensors(ctx, tx, q, sc)
		if err != nil {
			return vizResponse{}, err
		}
	}
	chosen, _, err := loadSensorSet(ctx, q, gwMac)
	if err != nil {
		return vizResponse{}, err
	}
	limit := cfg.Stale
	if limit <= 0 {
		limit = 600
	}

	readingsByMAC := map[string][]observation{}
	if len(scopeSensors) > 0 {
		var placeholders []string
		args := make([]any, 0, len(scopeSensors)+2)
		for _, sn := range scopeSensors {
			placeholders = append(placeholders, "?")
			args = append(args, sn.Mac)
		}
		args = append(args, max(earliest-1, fetchStart-limit), sc.latestEnd())
		query := `SELECT mac, measured, temperature, humidity, pressure, accel_x, accel_y, accel_z
 FROM readings WHERE mac IN (` + strings.Join(placeholders, ",") + `) AND measured > ? AND measured <= ?
 ORDER BY mac, measured, id`
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return vizResponse{}, err
		}
		for rows.Next() {
			var mac string
			var obs observation
			if err := rows.Scan(&mac, &obs.Time, &obs.Temperature, &obs.Humidity, &obs.Pressure, &obs.x, &obs.y, &obs.z); err != nil {
				rows.Close()
				return vizResponse{}, err
			}
			readingsByMAC[mac] = append(readingsByMAC[mac], obs)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return vizResponse{}, err
		}
		rows.Close()
	}
	_ = tx.Rollback()

	refs := make([]sensorRef, len(scopeSensors))
	metas := make([]vizSensorMeta, len(scopeSensors))
	totalFocusReadings := 0
	for i, sn := range scopeSensors {
		refs[i] = makeSensorRef(fmt.Sprintf("s%d", i+1), sn, chosen.role(sn.Mac))
		m := vizSensorMeta{
			Mac:      sn.Mac,
			Name:     sn.Name,
			Label:    refs[i].displayName(),
			Position: sn.Position,
		}
		if isAdmin {
			m.TempMin = refs[i].TempMin
			m.TempMax = refs[i].TempMax
			m.HumidityMin = refs[i].HumidityMin
			m.HumidityMax = refs[i].HumidityMax
		}
		metas[i] = m
		for _, o := range readingsByMAC[sn.Mac] {
			if o.Time >= req.Start && o.Time <= req.End {
				totalFocusReadings++
				break
			}
		}
	}

	resp := vizResponse{
		Type:            req.Type,
		Metric:          req.Metric,
		SecondaryMetric: req.SecondaryMetric,
		Mode:            req.Mode,
		Unit:            vizMetricUnit(req.Metric),
		SecondaryUnit:   vizMetricUnit(req.SecondaryMetric),
		Timezone:        tzName,
		Start:           req.Start,
		End:             req.End,
		Highlight:       req.Highlight,
		HighlightStart:  req.HighlightStart,
		HighlightEnd:    req.HighlightEnd,
		Sensors:         metas,
		Expired:         totalFocusReadings == 0,
	}

	switch req.Type {
	case "timeseries":
		resp.Data = vizTimeseries(refs, readingsByMAC, sc, req.Metric, limit)
	case "baseline_band":
		resp.Data, resp.Note = vizBaselineBand(refs, readingsByMAC, sc, earliest, req.Metric, limit, zone)
	case "daily_heatmap":
		resp.Data, resp.Mode = vizDailyHeatmap(refs, readingsByMAC, sc, req.Metric, req.Mode, limit, zone, isAdmin)
	case "difference":
		resp.Data, resp.Note = vizDifference(refs, readingsByMAC, sc, req.Metric, limit)
	case "scatter":
		resp.Data, resp.Note = vizScatter(refs, readingsByMAC, sc, req.Metric, req.SecondaryMetric, limit, zone)
	case "correlation_matrix":
		resp.Data, resp.Mode, resp.Note = vizCorrelationMatrix(refs, readingsByMAC, sc, req.Metric, req.Mode, limit)
	case "time_lag":
		resp.Data, resp.Note = vizTimeLag(refs, readingsByMAC, sc, req.Metric, limit)
	case "event_timeline":
		resp.Data, resp.Mode = vizEventTimeline(refs, readingsByMAC, sc, req.Mode, limit, zone, isAdmin)
	case "range_distribution":
		resp.Data, resp.Note = vizRangeDistribution(refs, readingsByMAC, sc, req.Metric, limit, zone)
	case "overnight_cooling":
		resp.Data, resp.Mode, resp.Note = vizOvernightCooling(refs, readingsByMAC, sc, req.Mode, limit, zone)
	case "coverage":
		resp.Data, resp.Note = vizCoverage(refs, readingsByMAC, sc, cfg, limit, zone)
	case "period_comparison":
		resp.Data = vizPeriodComparison(refs, readingsByMAC, sc, req.Metric, limit, zone)
	}
	return resp, nil
}

// 1. Timeseries visualization (up to 480 buckets per sensor + optional baseline + events)
func vizTimeseries(refs []sensorRef, readingsByMAC map[string][]observation, sc analysisScope, metric string, limit int64) map[string]any {
	type tsPoint struct {
		T   int64   `json:"t"`
		V   float64 `json:"v"`
		Lo  float64 `json:"lo"`
		Hi  float64 `json:"hi"`
		Gap bool    `json:"gap,omitempty"`
	}
	type tsSeries struct {
		Mac      string    `json:"mac"`
		Label    string    `json:"label"`
		Points   []tsPoint `json:"points"`
		Baseline []tsPoint `json:"baseline,omitempty"`
	}
	type tsEvent struct {
		Mac    string  `json:"mac"`
		Kind   string  `json:"kind"`
		Start  int64   `json:"start"`
		Time   int64   `json:"time"`
		Amount float64 `json:"amount"`
	}

	dur := max(int64(1), sc.End-sc.Start)
	step := max(int64(1), dur/480+1)

	bucketize := func(obs []observation, start, end int64) []tsPoint {
		pts := []tsPoint{}
		var curSlot int64 = -1
		var acc summary
		var firstT, lastT int64
		flush := func(hasGap bool) {
			if acc.n == 0 {
				return
			}
			pts = append(pts, tsPoint{
				T:   firstT,
				V:   round2(acc.mean),
				Lo:  round2(acc.lo),
				Hi:  round2(acc.hi),
				Gap: hasGap,
			})
			acc = summary{}
		}
		var prevGap bool
		for _, o := range obs {
			if o.Time < start {
				continue
			}
			if o.Time > end {
				break
			}
			v, ok := obsMetricVal(o, metric)
			if !ok {
				continue
			}
			slot := (o.Time - start) / step
			isGap := lastT > 0 && o.Time-lastT > limit
			if curSlot != -1 && (slot != curSlot || isGap) {
				flush(prevGap)
				prevGap = isGap
			}
			if acc.n == 0 {
				firstT = o.Time
			}
			acc.add(v)
			curSlot = slot
			lastT = o.Time
		}
		flush(prevGap)
		return pts
	}

	series := make([]tsSeries, 0, len(refs))
	events := []tsEvent{}
	for _, ref := range refs {
		obs := readingsByMAC[ref.Mac]
		s := tsSeries{
			Mac:    ref.Mac,
			Label:  ref.displayName(),
			Points: bucketize(obs, sc.Start, sc.End),
		}
		if len(sc.Baseline) == 1 {
			bSpan := sc.Baseline[0]
			bDur := max(int64(1), bSpan.End-bSpan.Start)
			rawBase := bucketize(obs, bSpan.Start, bSpan.End)
			for i := range rawBase {
				// Map baseline time onto focus timeline for direct overlay.
				frac := float64(rawBase[i].T-bSpan.Start) / float64(bDur)
				rawBase[i].T = sc.Start + int64(frac*float64(dur))
			}
			s.Baseline = rawBase
		}
		series = append(series, s)
		evs := detectSensorEvents(obs, sc.Start, sc.End, sc.End, limit, 0)
		for _, e := range evs {
			if len(events) >= 120 {
				break
			}
			events = append(events, tsEvent{Mac: ref.Mac, Kind: e.Kind, Start: e.Start, Time: e.Time, Amount: round2(e.Amount)})
		}
	}
	return map[string]any{"series": series, "events": events}
}

// 2. Historical baseline bands (percentile bands or fallback comparison lines)
func vizBaselineBand(refs []sensorRef, readingsByMAC map[string][]observation, sc analysisScope, earliest int64, metric string, limit int64, zone *time.Location) (map[string]any, string) {
	if len(refs) == 0 {
		return map[string]any{"mode": "none"}, "No sensor selected."
	}
	ref := refs[0]
	obs := readingsByMAC[ref.Mac]
	dur := max(int64(1), sc.End-sc.Start)

	// Determine slot step (~48-96 slots across focus).
	numSlots := 48
	if dur <= 2*3600 {
		numSlots = 24
	} else if dur > 3*86400 {
		numSlots = 96
	}
	step := max(int64(60), dur/int64(numSlots))
	numSlots = int((dur + step - 1) / step)
	if numSlots > 120 {
		step = dur/120 + 1
		numSlots = int((dur + step - 1) / step)
	}

	focusSegs := buildSegments(obs, sc.Start, sc.End, sc.End, limit)
	focusSlots := make([]weighted, numSlots)
	for _, seg := range focusSegs {
		v, ok := obsMetricVal(seg.obs, metric)
		if !ok {
			continue
		}
		cur := seg.start
		for cur < seg.end {
			idx := int((cur - sc.Start) / step)
			if idx < 0 || idx >= numSlots {
				break
			}
			until := min(seg.end, sc.Start+int64(idx+1)*step)
			focusSlots[idx].add(v, until-cur)
			cur = until
		}
	}

	// Build comparable prior periods (shifted by whole days for <= 24h, or by period multiples for longer windows).
	periodShift := int64(86400)
	maxHist := 14
	if dur > 86400 {
		periodShift = dur
		maxHist = 5
	}
	histBySlot := make([][]float64, numSlots)
	type indLine struct {
		Label  string     `json:"label"`
		Points []*float64 `json:"points"`
	}
	lines := []indLine{}
	qualifyingPeriods := 0

	for p := 1; p <= maxHist; p++ {
		pStart := sc.Start - int64(p)*periodShift
		pEnd := sc.End - int64(p)*periodShift
		if pStart < earliest {
			break
		}
		segs := buildSegments(obs, pStart, pEnd, sc.End, limit)
		if len(segs) == 0 {
			continue
		}
		slots := make([]weighted, numSlots)
		coveredSlots := 0
		for _, seg := range segs {
			v, ok := obsMetricVal(seg.obs, metric)
			if !ok {
				continue
			}
			cur := seg.start
			for cur < seg.end {
				idx := int((cur - pStart) / step)
				if idx < 0 || idx >= numSlots {
					break
				}
				until := min(seg.end, pStart+int64(idx+1)*step)
				slots[idx].add(v, until-cur)
				cur = until
			}
		}
		pts := make([]*float64, numSlots)
		for i := range numSlots {
			if slots[i].seconds > 0 {
				coveredSlots++
				v := round2(slots[i].mean)
				pts[i] = &v
				histBySlot[i] = append(histBySlot[i], v)
			}
		}
		if coveredSlots > 0 {
			qualifyingPeriods++
			if len(lines) < 4 {
				lines = append(lines, indLine{
					Label:  time.Unix(pStart, 0).In(zone).Format("Jan 2 15:04"),
					Points: pts,
				})
			}
		}
	}

	type bandPoint struct {
		T         int64    `json:"t"`
		Label     string   `json:"label"`
		Focus     *float64 `json:"focus"`
		Median    *float64 `json:"median"`
		P25       *float64 `json:"p25"`
		P75       *float64 `json:"p75"`
		P10       *float64 `json:"p10"`
		P90       *float64 `json:"p90"`
		Min       *float64 `json:"min"`
		Max       *float64 `json:"max"`
		Count     int      `json:"count"`
		Excursion string   `json:"excursion,omitempty"` // "above" or "below"
	}

	mode := "percentile"
	note := fmt.Sprintf("Historical band derived from %d comparable prior periods (10th–90th percentile and interquartile range).", qualifyingPeriods)
	if qualifyingPeriods == 0 {
		mode = "none"
		note = "No comparable historical periods available for this sensor."
	} else if qualifyingPeriods < 4 {
		mode = "lines"
		note = fmt.Sprintf("Only %d comparable historical periods available; showing individual comparison lines and min/max envelope instead of percentile bands.", qualifyingPeriods)
	}

	points := make([]bandPoint, numSlots)
	for i := range numSlots {
		t := sc.Start + int64(i)*step
		bp := bandPoint{
			T:     t,
			Label: time.Unix(t, 0).In(zone).Format("Jan 2 15:04"),
			Count: len(histBySlot[i]),
		}
		if focusSlots[i].seconds > 0 {
			v := round2(focusSlots[i].mean)
			bp.Focus = &v
		}
		if len(histBySlot[i]) > 0 {
			vals := slices.Clone(histBySlot[i])
			slices.Sort(vals)
			lo, hi := vals[0], vals[len(vals)-1]
			med := round2(percentileSorted(vals, 50))
			p25 := round2(percentileSorted(vals, 25))
			p75 := round2(percentileSorted(vals, 75))
			p10 := round2(percentileSorted(vals, 10))
			p90 := round2(percentileSorted(vals, 90))
			bp.Min, bp.Max = &lo, &hi
			bp.Median, bp.P25, bp.P75, bp.P10, bp.P90 = &med, &p25, &p75, &p10, &p90
			if bp.Focus != nil {
				if mode == "percentile" {
					if *bp.Focus > p90 {
						bp.Excursion = "above"
					} else if *bp.Focus < p10 {
						bp.Excursion = "below"
					}
				} else {
					if *bp.Focus > hi {
						bp.Excursion = "above"
					} else if *bp.Focus < lo {
						bp.Excursion = "below"
					}
				}
			}
		}
		points[i] = bp
	}

	return map[string]any{
		"sensorMac":         ref.Mac,
		"sensorLabel":       ref.displayName(),
		"mode":              mode,
		"qualifyingPeriods": qualifyingPeriods,
		"points":            points,
		"individualLines":   lines,
	}, note
}

func percentileSorted(sorted []float64, p float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if n == 1 {
		return sorted[0]
	}
	pos := (p / 100.0) * float64(n-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	if lo == hi {
		return sorted[lo]
	}
	frac := pos - float64(lo)
	return sorted[lo] + frac*(sorted[hi]-sorted[lo])
}

var heatmapModes = map[string]bool{"value": true, "mean_diff": true, "median_diff": true, "range_outside": true, "events": true}

// 3. Daily pattern heatmap (local dates x 24 local hours, DST-aware)
func vizDailyHeatmap(refs []sensorRef, readingsByMAC map[string][]observation, sc analysisScope, metric, mode string, limit int64, zone *time.Location, isAdmin bool) (map[string]any, string) {
	if !heatmapModes[mode] || (mode == "range_outside" && !isAdmin) {
		mode = "value"
	}
	if len(refs) == 0 {
		return map[string]any{"dates": []string{}, "cells": [][]any{}}, mode
	}
	ref := refs[0]
	obs := readingsByMAC[ref.Mac]
	segs := buildSegments(obs, sc.Start, sc.End, sc.End, limit)

	type hourBucket struct {
		w           weighted
		outsideSecs int64
		totalSecs   int64
		events      int
	}
	grid := map[string]*[24]hourBucket{}
	allDates := []string{}
	seenDate := map[string]bool{}

	// Enumerate all local dates covered by [Start, End] (capped at 90 most recent days for responsive heatmaps).
	startLocal := time.Unix(sc.Start, 0).In(zone)
	endLocal := time.Unix(sc.End, 0).In(zone)
	y, m, d := startLocal.Date()
	curDay := time.Date(y, m, d, 0, 0, 0, 0, zone)
	for curDay.Unix() <= endLocal.Unix() {
		key := curDay.Format("2006-01-02")
		if !seenDate[key] {
			seenDate[key] = true
			allDates = append(allDates, key)
			grid[key] = &[24]hourBucket{}
		}
		cy, cm, cd := curDay.Date()
		curDay = time.Date(cy, cm, cd+1, 0, 0, 0, 0, zone)
	}
	if len(allDates) > 90 {
		allDates = allDates[len(allDates)-90:]
	}

	var loBound, hiBound *float64
	if isAdmin {
		if metric == "temperature" {
			loBound, hiBound = ref.TempMin, ref.TempMax
		} else if metric == "humidity" {
			loBound, hiBound = ref.HumidityMin, ref.HumidityMax
		}
	}

	for _, seg := range segs {
		v, ok := obsMetricVal(seg.obs, metric)
		if !ok {
			continue
		}
		cur := seg.start
		for cur < seg.end {
			lt := time.Unix(cur, 0).In(zone)
			hy, hm, hd := lt.Date()
			nextHour := time.Date(hy, hm, hd, lt.Hour()+1, 0, 0, 0, zone).Unix()
			if nextHour <= cur {
				nextHour = cur + 3600
			}
			until := min(seg.end, nextHour)
			dt := until - cur
			key := lt.Format("2006-01-02")
			if row, exists := grid[key]; exists && dt > 0 {
				hb := &row[lt.Hour()]
				hb.w.add(v, dt)
				hb.totalSecs += dt
				if (loBound != nil && v < *loBound) || (hiBound != nil && v > *hiBound) {
					hb.outsideSecs += dt
				}
			}
			cur = until
		}
	}

	evs := detectSensorEvents(obs, sc.Start, sc.End, sc.End, limit, 0)
	for _, e := range evs {
		lt := time.Unix(e.Time, 0).In(zone)
		if row, ok := grid[lt.Format("2006-01-02")]; ok {
			row[lt.Hour()].events++
		}
	}

	// Compute overall mean & median across populated cells for deviation modes.
	var populated []float64
	var sumAll float64
	for _, date := range allDates {
		row := grid[date]
		for h := range 24 {
			if row[h].w.seconds > 0 {
				populated = append(populated, row[h].w.mean)
				sumAll += row[h].w.mean
			}
		}
	}
	var overallMean, overallMedian float64
	if len(populated) > 0 {
		overallMean = sumAll / float64(len(populated))
		slices.Sort(populated)
		overallMedian = medianSorted(populated)
	}

	type heatCell struct {
		V          float64 `json:"v"`
		Raw        float64 `json:"raw"`
		CoveredPct float64 `json:"coveredPct"`
		Events     int     `json:"events,omitempty"`
		OutsidePct float64 `json:"outsidePct,omitempty"`
		Start      int64   `json:"start"`
		End        int64   `json:"end"`
	}

	cells := make([][]*heatCell, len(allDates))
	minVal, maxVal := math.Inf(1), math.Inf(-1)
	diverging := mode == "mean_diff" || mode == "median_diff"
	for r, date := range allDates {
		cells[r] = make([]*heatCell, 24)
		row := grid[date]
		parsed, _ := time.ParseInLocation("2006-01-02", date, zone)
		py, pm, pd := parsed.Date()
		for h := range 24 {
			hb := row[h]
			if hb.w.seconds == 0 && mode != "events" {
				continue
			}
			hStart := time.Date(py, pm, pd, h, 0, 0, 0, zone).Unix()
			hEnd := time.Date(py, pm, pd, h+1, 0, 0, 0, zone).Unix()
			hDur := max(int64(1), hEnd-hStart)
			covPct := round1(min(100, 100*float64(hb.w.seconds)/float64(hDur)))
			outPct := 0.0
			if hb.totalSecs > 0 {
				outPct = round1(100 * float64(hb.outsideSecs) / float64(hb.totalSecs))
			}
			var val float64
			switch mode {
			case "mean_diff":
				val = round2(hb.w.mean - overallMean)
			case "median_diff":
				val = round2(hb.w.mean - overallMedian)
			case "range_outside":
				val = outPct
			case "events":
				if hb.events == 0 && hb.w.seconds == 0 {
					continue
				}
				val = float64(hb.events)
			default:
				val = round2(hb.w.mean)
			}
			minVal = min(minVal, val)
			maxVal = max(maxVal, val)
			cells[r][h] = &heatCell{
				V:          val,
				Raw:        round2(hb.w.mean),
				CoveredPct: covPct,
				Events:     hb.events,
				OutsidePct: outPct,
				Start:      hStart,
				End:        hEnd,
			}
		}
	}
	if math.IsInf(minVal, 1) {
		minVal, maxVal = 0, 1
	}
	return map[string]any{
		"sensorMac":     ref.Mac,
		"sensorLabel":   ref.displayName(),
		"dates":         allDates,
		"cells":         cells,
		"min":           round2(minVal),
		"max":           round2(maxVal),
		"diverging":     diverging,
		"overallMean":   round2(overallMean),
		"overallMedian": round2(overallMedian),
		"hasRange":      loBound != nil || hiBound != nil,
	}, mode
}

// 4. Cross-sensor difference chart (Sensor A - Sensor B over overlapping intervals)
func vizDifference(refs []sensorRef, readingsByMAC map[string][]observation, sc analysisScope, metric string, limit int64) (map[string]any, string) {
	if len(refs) < 2 {
		return map[string]any{"points": []any{}}, "Select two sensors to compare differences."
	}
	a, b := refs[0], refs[1]
	dur := max(int64(1), sc.End-sc.Start)
	step := max(int64(60), dur/360)
	segsA := buildSegments(readingsByMAC[a.Mac], sc.Start, sc.End, sc.End, limit)
	segsB := buildSegments(readingsByMAC[b.Mac], sc.Start, sc.End, sc.End, limit)

	metricIdx := metricToGridIdx(metric)
	ga := buildAlignedGrid(segsA, sc.Start, sc.End, step)
	gb := buildAlignedGrid(segsB, sc.Start, sc.End, step)

	var baseDiffs []*float64
	if len(sc.Baseline) == 1 {
		bSpan := sc.Baseline[0]
		bStep := max(int64(60), (bSpan.End-bSpan.Start)/int64(max(1, len(ga.slots))))
		bga := buildAlignedGrid(buildSegments(readingsByMAC[a.Mac], bSpan.Start, bSpan.End, sc.End, limit), bSpan.Start, bSpan.End, bStep)
		bgb := buildAlignedGrid(buildSegments(readingsByMAC[b.Mac], bSpan.Start, bSpan.End, sc.End, limit), bSpan.Start, bSpan.End, bStep)
		baseDiffs = make([]*float64, len(ga.slots))
		for i := range ga.slots {
			if i < len(bga.slots) && i < len(bgb.slots) {
				sa, sb := bga.slots[i].vals[metricIdx], bgb.slots[i].vals[metricIdx]
				if sa.seconds > 0 && sb.seconds > 0 {
					d := round2(sa.mean - sb.mean)
					baseDiffs[i] = &d
				}
			}
		}
	}

	type diffPoint struct {
		T            int64    `json:"t"`
		Diff         *float64 `json:"diff"`
		A            *float64 `json:"a,omitempty"`
		B            *float64 `json:"b,omitempty"`
		BaselineDiff *float64 `json:"baselineDiff,omitempty"`
	}
	points := make([]diffPoint, 0, len(ga.slots))
	var vals []float64
	var sharedSecs int64
	for i := range ga.slots {
		t := ga.start + int64(i)*ga.step
		dp := diffPoint{T: t}
		if i < len(baseDiffs) {
			dp.BaselineDiff = baseDiffs[i]
		}
		sa, sb := ga.slots[i].vals[metricIdx], gb.slots[i].vals[metricIdx]
		if sa.seconds > 0 && sb.seconds > 0 {
			sharedSecs += min(sa.seconds, sb.seconds)
			va, vb := round2(sa.mean), round2(sb.mean)
			d := round2(sa.mean - sb.mean)
			dp.A, dp.B, dp.Diff = &va, &vb, &d
			vals = append(vals, d)
		}
		points = append(points, dp)
	}
	overlapPct := round1(100 * float64(sharedSecs) / float64(dur))
	var meanD, minD, maxD, sd float64
	if len(vals) > 0 {
		minD, maxD = vals[0], vals[0]
		for _, v := range vals {
			meanD += v
			minD = min(minD, v)
			maxD = max(maxD, v)
		}
		meanD /= float64(len(vals))
		var m2 float64
		for _, v := range vals {
			m2 += (v - meanD) * (v - meanD)
		}
		sd = math.Sqrt(m2 / float64(len(vals)))
	}
	note := fmt.Sprintf("Difference = %s minus %s over %.1f%% overlapping coverage (%d aligned intervals).", a.displayName(), b.displayName(), overlapPct, len(vals))
	return map[string]any{
		"sensorA": a.Mac, "labelA": a.displayName(),
		"sensorB": b.Mac, "labelB": b.displayName(),
		"points": points,
		"stats": map[string]any{
			"meanDiff": round2(meanD), "minDiff": round2(minD), "maxDiff": round2(maxD),
			"sd": round2(sd), "overlapPct": overlapPct, "samples": len(vals),
		},
	}, note
}

// 5. Scatter plot (aligned intervals between two sensors or two metrics)
func vizScatter(refs []sensorRef, readingsByMAC map[string][]observation, sc analysisScope, metricX, metricY string, limit int64, zone *time.Location) (map[string]any, string) {
	if len(refs) == 0 {
		return map[string]any{"points": []any{}}, "Select at least one sensor."
	}
	a := refs[0]
	b := a
	if len(refs) >= 2 {
		b = refs[1]
	}
	if metricY == "" {
		if a.Mac == b.Mac {
			if metricX == "temperature" {
				metricY = "humidity"
			} else {
				metricY = "temperature"
			}
		} else {
			metricY = metricX
		}
	}
	dur := max(int64(1), sc.End-sc.Start)
	step := max(int64(300), dur/300)
	ga := buildAlignedGrid(buildSegments(readingsByMAC[a.Mac], sc.Start, sc.End, sc.End, limit), sc.Start, sc.End, step)
	gb := buildAlignedGrid(buildSegments(readingsByMAC[b.Mac], sc.Start, sc.End, sc.End, limit), sc.Start, sc.End, step)
	ix, iy := metricToGridIdx(metricX), metricToGridIdx(metricY)

	type scatterPt struct {
		T    int64   `json:"t"`
		X    float64 `json:"x"`
		Y    float64 `json:"y"`
		Hour int     `json:"hour"`
	}
	pts := []scatterPt{}
	var xs, ys []float64
	var sharedSecs int64
	for i := range ga.slots {
		sa, sb := ga.slots[i].vals[ix], gb.slots[i].vals[iy]
		if sa.seconds > 0 && sb.seconds > 0 {
			sharedSecs += min(sa.seconds, sb.seconds)
			t := ga.start + int64(i)*ga.step
			xv, yv := round2(sa.mean), round2(sb.mean)
			pts = append(pts, scatterPt{T: t, X: xv, Y: yv, Hour: time.Unix(t, 0).In(zone).Hour()})
			xs = append(xs, sa.mean)
			ys = append(ys, sb.mean)
		}
	}
	overlapPct := round1(100 * float64(sharedSecs) / float64(dur))
	corr := pearsonCorrelation(xs, ys)
	var slope, intercept, r2 *float64
	hasTrend := false
	if corr != nil && len(xs) >= 5 {
		var mx, my float64
		for i := range xs {
			mx += xs[i]
			my += ys[i]
		}
		mx /= float64(len(xs))
		my /= float64(len(ys))
		var sxx, sxy float64
		for i := range xs {
			sxx += (xs[i] - mx) * (xs[i] - mx)
			sxy += (xs[i] - mx) * (ys[i] - my)
		}
		if sxx > 1e-12 {
			sl := round2(sxy / sxx)
			ic := round2(my - (sxy/sxx)*mx)
			r2v := round2((*corr) * (*corr))
			slope, intercept, r2 = &sl, &ic, &r2v
			hasTrend = true
		}
	}
	note := fmt.Sprintf("Each point represents a %d-minute aligned interval (%.1f%% shared coverage). Statistical association does not establish causation.", step/60, overlapPct)
	return map[string]any{
		"sensorA": a.Mac, "labelA": a.displayName(),
		"sensorB": b.Mac, "labelB": b.displayName(),
		"metricX": metricX, "unitX": vizMetricUnit(metricX),
		"metricY": metricY, "unitY": vizMetricUnit(metricY),
		"points":      pts,
		"correlation": corr,
		"rSquared":    r2,
		"slope":       slope,
		"intercept":   intercept,
		"hasTrend":    hasTrend,
		"sampleCount": len(pts),
		"overlapPct":  overlapPct,
	}, note
}

// 6. Correlation heatmap matrix (level or consecutive-change correlation across sensors)
func vizCorrelationMatrix(refs []sensorRef, readingsByMAC map[string][]observation, sc analysisScope, metric, mode string, limit int64) (map[string]any, string, string) {
	if mode != "change" {
		mode = "level"
	}
	dur := max(int64(1), sc.End-sc.Start)
	step := crossSensorGridStep(dur)
	idx := metricToGridIdx(metric)

	grids := make([]sensorGrid, len(refs))
	for i, r := range refs {
		grids[i] = buildAlignedGrid(buildSegments(readingsByMAC[r.Mac], sc.Start, sc.End, sc.End, limit), sc.Start, sc.End, step)
	}
	type corrCell struct {
		R          *float64 `json:"r"`
		OverlapPct float64  `json:"overlapPct"`
		Samples    int      `json:"samples"`
	}
	n := len(refs)
	matrix := make([][]corrCell, n)
	for i := range n {
		matrix[i] = make([]corrCell, n)
		for j := range n {
			if i == j {
				one := 1.0
				matrix[i][j] = corrCell{R: &one, OverlapPct: 100, Samples: len(grids[i].slots)}
				continue
			}
			ga, gb := grids[i], grids[j]
			var xs, ys []float64
			var sharedSecs int64
			var prevA, prevB float64
			prevOK := false
			for k := range ga.slots {
				if k >= len(gb.slots) {
					break
				}
				sa, sb := ga.slots[k].vals[idx], gb.slots[k].vals[idx]
				if sa.seconds > 0 && sb.seconds > 0 {
					sharedSecs += min(sa.seconds, sb.seconds)
					if mode == "change" {
						if prevOK {
							xs = append(xs, sa.mean-prevA)
							ys = append(ys, sb.mean-prevB)
						}
						prevA, prevB = sa.mean, sb.mean
						prevOK = true
					} else {
						xs = append(xs, sa.mean)
						ys = append(ys, sb.mean)
					}
				} else {
					prevOK = false
				}
			}
			overlapPct := round1(100 * float64(sharedSecs) / float64(dur))
			var r *float64
			if overlapPct >= 15.0 && len(xs) >= 3 {
				r = pearsonCorrelation(xs, ys)
			}
			matrix[i][j] = corrCell{R: r, OverlapPct: overlapPct, Samples: len(xs)}
		}
	}
	note := "Pearson correlation on aligned intervals. Blank cells indicate insufficient overlap or constant values. Correlation does not prove causation."
	if mode == "change" {
		note = "Correlation of consecutive interval changes (reduces shared long-term trend bias). Blank cells indicate insufficient overlap or constant values."
	}
	return map[string]any{
		"sensors": refs,
		"cells":   matrix,
		"stepMin": step / 60,
	}, mode, note
}

// 7. Time-lag visualization (bounded lag curve + aligned change series)
func vizTimeLag(refs []sensorRef, readingsByMAC map[string][]observation, sc analysisScope, metric string, limit int64) (map[string]any, string) {
	if len(refs) < 2 {
		return map[string]any{"lags": []any{}}, "Select two sensors to investigate response delays."
	}
	a, b := refs[0], refs[1]
	dur := max(int64(1), sc.End-sc.Start)
	step := crossSensorGridStep(dur)
	idx := metricToGridIdx(metric)
	ga := buildAlignedGrid(buildSegments(readingsByMAC[a.Mac], sc.Start, sc.End, sc.End, limit), sc.Start, sc.End, step)
	gb := buildAlignedGrid(buildSegments(readingsByMAC[b.Mac], sc.Start, sc.End, sc.End, limit), sc.Start, sc.End, step)

	n := len(ga.slots)
	maxLagSlots := min(12, int(3*3600/max(int64(1), step)))
	diffA := make([]*float64, n)
	diffB := make([]*float64, n)
	for i := 1; i < n; i++ {
		if ga.slots[i].vals[idx].seconds > 0 && ga.slots[i-1].vals[idx].seconds > 0 {
			d := ga.slots[i].vals[idx].mean - ga.slots[i-1].vals[idx].mean
			diffA[i] = &d
		}
		if i < len(gb.slots) && gb.slots[i].vals[idx].seconds > 0 && gb.slots[i-1].vals[idx].seconds > 0 {
			d := gb.slots[i].vals[idx].mean - gb.slots[i-1].vals[idx].mean
			diffB[i] = &d
		}
	}

	type lagPoint struct {
		Minutes int      `json:"minutes"`
		R       *float64 `json:"r"`
		Samples int      `json:"samples"`
	}
	lags := []lagPoint{}
	for lag := -maxLagSlots; lag <= maxLagSlots; lag++ {
		var xs, ys []float64
		for i := 1; i < n; i++ {
			j := i + lag
			if j < 1 || j >= n {
				continue
			}
			if diffA[i] != nil && diffB[j] != nil {
				xs = append(xs, *diffA[i])
				ys = append(ys, *diffB[j])
			}
		}
		var r *float64
		if len(xs) >= 8 {
			r = pearsonCorrelation(xs, ys)
		}
		lags = append(lags, lagPoint{Minutes: int(int64(lag) * step / 60), R: r, Samples: len(xs)})
	}
	bestMin, bestR := bestSupportedLag(ga, gb, idx)
	suppressed := bestMin == nil

	type pt struct {
		T int64    `json:"t"`
		A *float64 `json:"a"`
		B *float64 `json:"b"`
	}
	series := make([]pt, 0, n)
	for i := range n {
		p := pt{T: ga.start + int64(i)*step}
		if ga.slots[i].vals[idx].seconds > 0 {
			v := round2(ga.slots[i].vals[idx].mean)
			p.A = &v
		}
		if i < len(gb.slots) && gb.slots[i].vals[idx].seconds > 0 {
			v := round2(gb.slots[i].vals[idx].mean)
			p.B = &v
		}
		series = append(series, p)
	}

	signConv := fmt.Sprintf("Positive lag means %s changes after %s (computed on consecutive interval changes to reduce shared diurnal bias).", b.displayName(), a.displayName())
	note := signConv + " Strongest lag is an association only, not proof of causation."
	if suppressed {
		note = signConv + " Evidence for a specific delay is weak or ambiguous relative to lag 0."
	}
	return map[string]any{
		"sensorA":        a.Mac,
		"labelA":         a.displayName(),
		"sensorB":        b.Mac,
		"labelB":         b.displayName(),
		"signConvention": signConv,
		"lags":           lags,
		"bestLagMinutes": bestMin,
		"bestLagR":       bestR,
		"suppressed":     suppressed,
		"series":         series,
	}, note
}

// 8. Event timeline (instant markers + sustained spans including threshold excursions)
func vizEventTimeline(refs []sensorRef, readingsByMAC map[string][]observation, sc analysisScope, mode string, limit int64, zone *time.Location, isAdmin bool) (map[string]any, string) {
	if mode != "kind" {
		mode = "sensor"
	}
	type timelineItem struct {
		Mac             string   `json:"mac"`
		SensorLabel     string   `json:"sensorLabel"`
		Kind            string   `json:"kind"` // cooling, humidity, motion, rotation, gap, excursion
		Start           int64    `json:"start"`
		End             int64    `json:"end"`
		Amount          float64  `json:"amount"`
		Unit            string   `json:"unit"`
		RecoveryMinutes *float64 `json:"recoveryMinutes,omitempty"`
		IsSpan          bool     `json:"isSpan"`
		Description     string   `json:"description"`
	}
	all := []timelineItem{}
	for _, ref := range refs {
		obs := readingsByMAC[ref.Mac]
		evs := detectSensorEvents(obs, sc.Start, sc.End, sc.End, limit, 0)
		for _, e := range evs {
			unit := ""
			desc := ""
			isSpan := e.Kind == "gap" || e.Time-e.Start >= 60
			switch e.Kind {
			case "cooling":
				unit = "°C"
				desc = fmt.Sprintf("%.1f °C drop", e.Amount)
			case "humidity":
				unit = "pp"
				desc = fmt.Sprintf("+%.1f pp spike", e.Amount)
			case "motion":
				unit = "g"
				desc = fmt.Sprintf("%.3f g movement", e.Amount)
				isSpan = false
			case "rotation":
				unit = "°"
				desc = fmt.Sprintf("%.0f° orientation shift", e.Amount)
				isSpan = false
			case "gap":
				unit = "s"
				desc = fmt.Sprintf("%.0f min reporting gap", e.Amount/60)
				isSpan = true
			}
			all = append(all, timelineItem{
				Mac:             ref.Mac,
				SensorLabel:     ref.displayName(),
				Kind:            e.Kind,
				Start:           e.Start,
				End:             e.Time,
				Amount:          round2(e.Amount),
				Unit:            unit,
				RecoveryMinutes: e.RecoveryMinutes,
				IsSpan:          isSpan,
				Description:     desc,
			})
		}
		// Add configured expected-range excursion spans when admin.
		if isAdmin {
			segs := buildSegments(obs, sc.Start, sc.End, sc.End, limit)
			for _, ex := range extractExcursionSpans(segs, ref) {
				all = append(all, timelineItem{
					Mac:         ref.Mac,
					SensorLabel: ref.displayName(),
					Kind:        "excursion",
					Start:       ex.start,
					End:         ex.end,
					Amount:      round2(ex.peak),
					Unit:        ex.unit,
					IsSpan:      true,
					Description: ex.desc,
				})
			}
		}
	}
	totalEvents := len(all)
	slices.SortFunc(all, func(a, b timelineItem) int { return cmp.Compare(a.Start, b.Start) })
	if len(all) > 300 {
		all = all[len(all)-300:]
	}
	return map[string]any{
		"items":       all,
		"totalEvents": totalEvents,
	}, mode
}

type excursionSpan struct {
	start, end int64
	peak       float64
	unit       string
	desc       string
}

func extractExcursionSpans(segs []supportedSegment, ref sensorRef) []excursionSpan {
	var out []excursionSpan
	run := func(metric, unit string, lo, hi *float64) {
		if lo == nil && hi == nil {
			return
		}
		var open bool
		var sStart, sEnd, lastEnd int64
		var peak float64
		var dir string
		flush := func() {
			if !open {
				return
			}
			out = append(out, excursionSpan{
				start: sStart, end: sEnd, peak: peak, unit: unit,
				desc: fmt.Sprintf("%s %s limit by %.1f %s", metric, dir, peak, unit),
			})
			open = false
		}
		for _, seg := range segs {
			if lastEnd > 0 && seg.start > lastEnd {
				flush()
			}
			v := seg.obs.Temperature
			if metric == "humidity" {
				v = seg.obs.Humidity
			}
			curDir := ""
			amt := 0.0
			if lo != nil && v < *lo {
				curDir = "below"
				amt = *lo - v
			} else if hi != nil && v > *hi {
				curDir = "above"
				amt = v - *hi
			}
			if curDir != "" {
				if !open || dir != curDir {
					flush()
					open = true
					dir = curDir
					sStart = seg.start
					sEnd = seg.end
					peak = amt
				} else {
					sEnd = seg.end
					peak = max(peak, amt)
				}
			} else {
				flush()
			}
			lastEnd = seg.end
		}
		flush()
	}
	run("temperature", "°C", ref.TempMin, ref.TempMax)
	run("humidity", "%", ref.HumidityMin, ref.HumidityMax)
	return out
}

// 9. Time outside expected ranges (stacked bars + previous period overlay)
func vizRangeDistribution(refs []sensorRef, readingsByMAC map[string][]observation, sc analysisScope, metric string, limit int64, zone *time.Location) (map[string]any, string) {
	if metric != "humidity" {
		metric = "temperature"
	}
	dur := max(int64(1), sc.End-sc.Start)
	baseDur := sc.baselineTotalSeconds()

	type row struct {
		Mac                string   `json:"mac"`
		Label              string   `json:"label"`
		Configured         bool     `json:"configured"`
		Min                *float64 `json:"min"`
		Max                *float64 `json:"max"`
		BelowPct           float64  `json:"belowPct"`
		WithinPct          float64  `json:"withinPct"`
		AbovePct           float64  `json:"abovePct"`
		UncoveredPct       float64  `json:"uncoveredPct"`
		PctOutsideCovered  float64  `json:"pctOutsideCovered"`
		Excursions         int      `json:"excursions"`
		LongestExcursionMn float64  `json:"longestExcursionMin"`
		BaselineOutsidePct *float64 `json:"baselineOutsidePct,omitempty"`
	}

	rows := make([]row, 0, len(refs))
	configuredCount := 0
	for _, ref := range refs {
		lo, hi := ref.TempMin, ref.TempMax
		if metric == "humidity" {
			lo, hi = ref.HumidityMin, ref.HumidityMax
		}
		r := row{Mac: ref.Mac, Label: ref.displayName(), Min: lo, Max: hi}
		if lo == nil && hi == nil {
			rows = append(rows, r)
			continue
		}
		configuredCount++
		r.Configured = true
		obs := readingsByMAC[ref.Mac]
		fEval := evaluateExpectedRange(buildSegments(obs, sc.Start, sc.End, sc.End, limit), dur, metric, lo, hi, zone)
		if fEval != nil {
			r.BelowPct = round1(100 * float64(fEval.BelowSeconds) / float64(dur))
			r.WithinPct = round1(100 * float64(fEval.WithinSeconds) / float64(dur))
			r.AbovePct = round1(100 * float64(fEval.AboveSeconds) / float64(dur))
			r.UncoveredPct = round1(max(0, 100-r.BelowPct-r.WithinPct-r.AbovePct))
			r.PctOutsideCovered = fEval.PctOutsideCovered
			r.Excursions = fEval.ExcursionCount
			r.LongestExcursionMn = round1(float64(fEval.LongestExcursionSeconds) / 60)
		}
		if baseDur > 0 {
			var baseSegs []supportedSegment
			for _, bsp := range sc.Baseline {
				baseSegs = append(baseSegs, buildSegments(obs, bsp.Start, bsp.End, sc.End, limit)...)
			}
			bEval := evaluateExpectedRange(baseSegs, baseDur, metric, lo, hi, zone)
			if bEval != nil && (bEval.BelowSeconds+bEval.WithinSeconds+bEval.AboveSeconds) > 0 {
				v := bEval.PctOutsideCovered
				r.BaselineOutsidePct = &v
			}
		}
		rows = append(rows, r)
	}
	note := "Percentages share the full selected period as denominator, including uncovered time. Limits reflect current owner-configured expected ranges."
	if configuredCount == 0 {
		note = "No expected " + metric + " ranges are configured yet. Configure bounds under Settings → Sensors."
	}
	return map[string]any{"metric": metric, "rows": rows, "configuredCount": configuredCount}, note
}

// 10. Overnight cooling curves (22:00-06:00 local time overlay, absolute & relative modes)
func vizOvernightCooling(refs []sensorRef, readingsByMAC map[string][]observation, sc analysisScope, mode string, limit int64, zone *time.Location) (map[string]any, string, string) {
	if mode != "relative" {
		mode = "absolute"
	}
	if len(refs) == 0 {
		return map[string]any{"nights": []any{}}, mode, "No sensor selected."
	}
	ref := refs[0]
	obs := readingsByMAC[ref.Mac]
	segs := buildSegments(obs, sc.Start, sc.End, sc.End, limit)
	_, agg := computeDailyAndOvernight(segs, sc.Start, sc.End, ref, zone)

	// Find an optional outdoor sensor in scope for context.
	var outdoorRef *sensorRef
	for i := range refs {
		if refs[i].Mac != ref.Mac && refs[i].isOutdoor() {
			cp := refs[i]
			outdoorRef = &cp
			break
		}
	}

	const numBins = 32 // 8 hours in 15-minute bins (22:00 -> 06:00)
	type curvePt struct {
		OffsetMin int      `json:"offsetMin"`
		Abs       *float64 `json:"abs"`
		Rel       *float64 `json:"rel"`
	}
	type nightCurve struct {
		Date        string    `json:"date"`
		Start       int64     `json:"start"`
		End         int64     `json:"end"`
		Qualifying  bool      `json:"qualifying"`
		TempChange  *float64  `json:"tempChange"`
		RatePerHour *float64  `json:"ratePerHour"`
		CoveragePct float64   `json:"coveragePct"`
		Points      []curvePt `json:"points"`
	}

	binNight := func(sensorSegs []supportedSegment, nStart, nEnd int64) []curvePt {
		binDur := max(int64(60), (nEnd-nStart)/numBins)
		slots := make([]weighted, numBins)
		for _, seg := range sensorSegs {
			if seg.end <= nStart || seg.start >= nEnd {
				continue
			}
			cur := max(seg.start, nStart)
			end := min(seg.end, nEnd)
			for cur < end {
				idx := int((cur - nStart) / binDur)
				if idx < 0 || idx >= numBins {
					break
				}
				until := min(end, nStart+int64(idx+1)*binDur)
				slots[idx].add(seg.obs.Temperature, until-cur)
				cur = until
			}
		}
		var startVal *float64
		for i := range min(2, numBins) {
			if slots[i].seconds > 0 {
				v := slots[i].mean
				startVal = &v
				break
			}
		}
		pts := make([]curvePt, numBins)
		for i := range numBins {
			pts[i].OffsetMin = i * 15
			if slots[i].seconds > 0 {
				a := round2(slots[i].mean)
				pts[i].Abs = &a
				if startVal != nil {
					r := round2(slots[i].mean - *startVal)
					pts[i].Rel = &r
				}
			}
		}
		return pts
	}

	nights := make([]nightCurve, 0, len(agg.Nights))
	absByBin := make([][]float64, numBins)
	relByBin := make([][]float64, numBins)
	var maxCooling *float64
	for _, n := range agg.Nights {
		pts := binNight(segs, n.NightStart, n.NightEnd)
		nights = append(nights, nightCurve{
			Date:        n.Date,
			Start:       n.NightStart,
			End:         n.NightEnd,
			Qualifying:  n.Qualifying,
			TempChange:  n.TempChange,
			RatePerHour: n.RatePerHour,
			CoveragePct: n.CoveragePct,
			Points:      pts,
		})
		if n.Qualifying {
			if n.TempChange != nil && (maxCooling == nil || *n.TempChange < *maxCooling) {
				v := *n.TempChange
				maxCooling = &v
			}
			for i, pt := range pts {
				if pt.Abs != nil {
					absByBin[i] = append(absByBin[i], *pt.Abs)
				}
				if pt.Rel != nil {
					relByBin[i] = append(relByBin[i], *pt.Rel)
				}
			}
		}
	}

	type medianPt struct {
		OffsetMin int      `json:"offsetMin"`
		AbsMed    *float64 `json:"absMed"`
		AbsP25    *float64 `json:"absP25"`
		AbsP75    *float64 `json:"absP75"`
		RelMed    *float64 `json:"relMed"`
		RelP25    *float64 `json:"relP25"`
		RelP75    *float64 `json:"relP75"`
	}
	medianCurve := make([]medianPt, numBins)
	for i := range numBins {
		medianCurve[i].OffsetMin = i * 15
		if len(absByBin[i]) > 0 {
			s := slices.Clone(absByBin[i])
			slices.Sort(s)
			m, p25, p75 := round2(percentileSorted(s, 50)), round2(percentileSorted(s, 25)), round2(percentileSorted(s, 75))
			medianCurve[i].AbsMed, medianCurve[i].AbsP25, medianCurve[i].AbsP75 = &m, &p25, &p75
		}
		if len(relByBin[i]) > 0 {
			s := slices.Clone(relByBin[i])
			slices.Sort(s)
			m, p25, p75 := round2(percentileSorted(s, 50)), round2(percentileSorted(s, 25)), round2(percentileSorted(s, 75))
			medianCurve[i].RelMed, medianCurve[i].RelP25, medianCurve[i].RelP75 = &m, &p25, &p75
		}
	}

	var outdoorMedian []curvePt
	outdoorLabel := ""
	if outdoorRef != nil && len(agg.Nights) > 0 {
		outdoorLabel = outdoorRef.displayName()
		outSegs := buildSegments(readingsByMAC[outdoorRef.Mac], sc.Start, sc.End, sc.End, limit)
		outAbs := make([][]float64, numBins)
		outRel := make([][]float64, numBins)
		for _, n := range agg.Nights {
			if !n.Qualifying {
				continue
			}
			for i, pt := range binNight(outSegs, n.NightStart, n.NightEnd) {
				if pt.Abs != nil {
					outAbs[i] = append(outAbs[i], *pt.Abs)
				}
				if pt.Rel != nil {
					outRel[i] = append(outRel[i], *pt.Rel)
				}
			}
		}
		outdoorMedian = make([]curvePt, numBins)
		for i := range numBins {
			outdoorMedian[i].OffsetMin = i * 15
			if len(outAbs[i]) > 0 {
				slices.Sort(outAbs[i])
				m := round2(percentileSorted(outAbs[i], 50))
				outdoorMedian[i].Abs = &m
			}
			if len(outRel[i]) > 0 {
				slices.Sort(outRel[i])
				m := round2(percentileSorted(outRel[i], 50))
				outdoorMedian[i].Rel = &m
			}
		}
	}

	note := fmt.Sprintf("Overnight windows span 22:00–06:00 local time (%d of %d evaluated nights met the ≥75%% coverage and boundary criteria). Overnight cooling depends on outdoor weather, heating schedules and ventilation.", agg.Qualifying, agg.TotalEvaluated)
	return map[string]any{
		"sensorMac":     ref.Mac,
		"sensorLabel":   ref.displayName(),
		"outdoorLabel":  outdoorLabel,
		"nights":        nights,
		"median":        medianCurve,
		"outdoorMedian": outdoorMedian,
		"stats": map[string]any{
			"qualifying":   agg.Qualifying,
			"total":        agg.TotalEvaluated,
			"meanChange":   agg.MeanChange,
			"medianChange": agg.MedianChange,
			"maxCooling":   maxCooling,
			"meanRate":     agg.MeanRatePerHr,
		},
	}, mode, note
}

// 11. Data coverage timeline
func vizCoverage(refs []sensorRef, readingsByMAC map[string][]observation, sc analysisScope, cfg db.Config, limit int64, zone *time.Location) (map[string]any, string) {
	dur := max(int64(1), sc.End-sc.Start)
	baseDur := sc.baselineTotalSeconds()

	type covSeg struct {
		Start int64  `json:"start"`
		End   int64  `json:"end"`
		Kind  string `json:"kind"` // covered, gap, stale
	}
	type covRow struct {
		Mac            string   `json:"mac"`
		Label          string   `json:"label"`
		FocusPct       float64  `json:"focusPct"`
		BaselinePct    float64  `json:"baselinePct"`
		LongestGap     int64    `json:"longestGap"`
		LatestAge      *int64   `json:"latestAge"`
		Fresh          bool     `json:"fresh"`
		QualifyingDays int      `json:"qualifyingDays"`
		TotalDays      int      `json:"totalDays"`
		Segments       []covSeg `json:"segments"`
	}

	rows := make([]covRow, 0, len(refs))
	for _, ref := range refs {
		obs := readingsByMAC[ref.Mac]
		focusSegs := buildSegments(obs, sc.Start, sc.End, sc.End, limit)
		var coveredSecs, longestGap int64
		timeline := []covSeg{}
		cursor := sc.Start

		appendSeg := func(s, e int64, kind string) {
			if e <= s {
				return
			}
			if len(timeline) > 0 && timeline[len(timeline)-1].Kind == kind && timeline[len(timeline)-1].End == s {
				timeline[len(timeline)-1].End = e
				return
			}
			timeline = append(timeline, covSeg{Start: s, End: e, Kind: kind})
		}

		for _, seg := range focusSegs {
			if seg.start > cursor {
				gapDur := seg.start - cursor
				longestGap = max(longestGap, gapDur)
				appendSeg(cursor, seg.start, "gap")
			}
			coveredSecs += seg.end - seg.start
			appendSeg(seg.start, seg.end, "covered")
			cursor = max(cursor, seg.end)
		}
		if cursor < sc.End {
			gapDur := sc.End - cursor
			longestGap = max(longestGap, gapDur)
			kind := "gap"
			if len(focusSegs) > 0 {
				kind = "stale"
			}
			appendSeg(cursor, sc.End, kind)
		}

		var baseCovered int64
		for _, bsp := range sc.Baseline {
			for _, seg := range buildSegments(obs, bsp.Start, bsp.End, sc.End, limit) {
				baseCovered += seg.end - seg.start
			}
		}

		days, _ := computeDailyAndOvernight(focusSegs, sc.Start, sc.End, ref, zone)
		qualDays := 0
		for _, d := range days {
			if d.CoveragePct >= 75 {
				qualDays++
			}
		}

		var latestAge *int64
		fresh := false
		for i := len(obs) - 1; i >= 0; i-- {
			if obs[i].Time <= sc.End {
				age := sc.End - obs[i].Time
				latestAge = &age
				fresh = age <= cfg.Stale
				break
			}
		}
		basePct := 0.0
		if baseDur > 0 {
			basePct = round1(100 * float64(baseCovered) / float64(baseDur))
		}
		rows = append(rows, covRow{
			Mac:            ref.Mac,
			Label:          ref.displayName(),
			FocusPct:       round1(100 * float64(coveredSecs) / float64(dur)),
			BaselinePct:    basePct,
			LongestGap:     longestGap,
			LatestAge:      latestAge,
			Fresh:          fresh,
			QualifyingDays: qualDays,
			TotalDays:      len(days),
			Segments:       timeline,
		})
	}
	note := fmt.Sprintf("Each reading covers up to %ds (freshness limit). ", limit)
	if cfg.RecordOnChange {
		note += fmt.Sprintf("Change-based recording is active (max interval %ds): stable sensors only store periodic heartbeats, which are not outages.", cfg.MaxIntervalSeconds)
	} else {
		note += fmt.Sprintf("Fixed-interval recording is active (%ds; 0 keeps every reading).", cfg.RecordIntervalSeconds)
	}
	return map[string]any{
		"recordOnChange":        cfg.RecordOnChange,
		"maxIntervalSeconds":    cfg.MaxIntervalSeconds,
		"recordIntervalSeconds": cfg.RecordIntervalSeconds,
		"staleSeconds":          limit,
		"rows":                  rows,
	}, note
}

// 12. Period comparison summary (focus vs baseline across sensors)
func vizPeriodComparison(refs []sensorRef, readingsByMAC map[string][]observation, sc analysisScope, metric string, limit int64, zone *time.Location) map[string]any {
	dur := max(int64(1), sc.End-sc.Start)
	baseDur := sc.baselineTotalSeconds()
	idx := metricToGridIdx(metric)

	type row struct {
		Mac               string   `json:"mac"`
		Label             string   `json:"label"`
		FocusMean         *float64 `json:"focusMean"`
		BaseMean          *float64 `json:"baseMean"`
		DeltaMean         *float64 `json:"deltaMean"`
		FocusMin          *float64 `json:"focusMin"`
		BaseMin           *float64 `json:"baseMin"`
		FocusMax          *float64 `json:"focusMax"`
		BaseMax           *float64 `json:"baseMax"`
		FocusSD           *float64 `json:"focusSd"`
		BaseSD            *float64 `json:"baseSd"`
		FocusCoverage     float64  `json:"focusCoverage"`
		BaseCoverage      float64  `json:"baseCoverage"`
		FocusEventsPerDay float64  `json:"focusEventsPerDay"`
		BaseEventsPerDay  float64  `json:"baseEventsPerDay"`
	}

	rows := make([]row, 0, len(refs))
	allSpans := sc.allSpans()
	for _, ref := range refs {
		obs := readingsByMAC[ref.Mac]
		var sr sensorReport
		sr.lastEnd = sc.Start
		for i := range obs {
			if i > 0 {
				sr.include(obs[i-1].point, min(obs[i].Time, obs[i-1].Time+limit), allSpans)
			}
		}
		if len(obs) > 0 {
			last := obs[len(obs)-1]
			sr.include(last.point, min(sc.End, last.Time+limit), allSpans)
		}
		f, b := sr.group[0][idx], sr.group[1][idx]
		r := row{
			Mac:           ref.Mac,
			Label:         ref.displayName(),
			FocusCoverage: round1(100 * float64(f.seconds) / float64(dur)),
		}
		if baseDur > 0 {
			r.BaseCoverage = round1(100 * float64(b.seconds) / float64(baseDur))
		}
		if f.seconds > 0 {
			m, lo, hi, sd := round2(f.mean), round2(f.lo), round2(f.hi), round2(math.Sqrt(max(0, f.m2/float64(f.seconds))))
			r.FocusMean, r.FocusMin, r.FocusMax, r.FocusSD = &m, &lo, &hi, &sd
		}
		if b.seconds > 0 {
			m, lo, hi, sd := round2(b.mean), round2(b.lo), round2(b.hi), round2(math.Sqrt(max(0, b.m2/float64(b.seconds))))
			r.BaseMean, r.BaseMin, r.BaseMax, r.BaseSD = &m, &lo, &hi, &sd
		}
		if r.FocusMean != nil && r.BaseMean != nil {
			d := round2(*r.FocusMean - *r.BaseMean)
			r.DeltaMean = &d
		}
		fe := detectSensorEvents(obs, sc.Start, sc.End, sc.End, limit, 0)
		var be []detectedEvent
		for _, bsp := range sc.Baseline {
			be = append(be, detectSensorEvents(obs, bsp.Start, bsp.End, sc.End, limit, 1)...)
		}
		if f.seconds > 0 {
			r.FocusEventsPerDay = round1(float64(len(fe)) * 86400 / float64(f.seconds))
		}
		if b.seconds > 0 {
			r.BaseEventsPerDay = round1(float64(len(be)) * 86400 / float64(b.seconds))
		}
		rows = append(rows, r)
	}
	baseLabel := "No comparison"
	if len(sc.Baseline) == 1 {
		baseLabel = fmt.Sprintf("%s – %s", time.Unix(sc.Baseline[0].Start, 0).In(zone).Format("Jan 2 15:04"), time.Unix(sc.Baseline[0].End, 0).In(zone).Format("Jan 2 15:04"))
	} else if len(sc.Baseline) > 1 {
		baseLabel = fmt.Sprintf("%d prior matching windows", len(sc.Baseline))
	}
	return map[string]any{
		"focusLabel":    fmt.Sprintf("%s – %s", time.Unix(sc.Start, 0).In(zone).Format("Jan 2 15:04"), time.Unix(sc.End, 0).In(zone).Format("Jan 2 15:04")),
		"baselineLabel": baseLabel,
		"rows":          rows,
	}
}

func metricToGridIdx(metric string) int {
	switch metric {
	case "humidity":
		return 1
	case "pressure":
		return 2
	case "dewPoint":
		return 3
	default:
		return 0
	}
}
