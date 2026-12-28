// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/silverbaum/ruuvi-dash/internal/db"
)

const (
	promptVersion = "2026-12-v7"
	schemaVersion = 3
	statsVersion  = 2
)

var allowedObjectives = map[string]bool{
	"overview":       true,
	"anomalies":      true,
	"indoor_climate": true,
	"heating":        true,
	"sensor_health":  true,
	"custom":         true,
}

var allowedAnalysisMetrics = map[string]bool{
	"temperature":  true,
	"humidity":     true,
	"pressure":     true,
	"dewPoint":     true,
	"acceleration": true,
}

var allowedCompareModes = map[string]bool{
	"preset":        true,
	"previous":      true,
	"same_days":     true,
	"previous_week": true,
	"custom":        true,
	"none":          true,
}

var allowedCategories = map[string]bool{
	"temperature_anomaly":       true,
	"humidity_anomaly":          true,
	"moisture_pattern":          true,
	"overnight_cooling":         true,
	"threshold_excursion":       true,
	"sensor_movement":           true,
	"sensor_availability":       true,
	"environmental_improvement": true,
	"cross_sensor_difference":   true,
}

var allowedDirections = map[string]bool{
	"increase": true,
	"decrease": true,
	"shift":    true,
	"spike":    true,
	"drop":     true,
	"gap":      true,
	"stable":   true,
	"mixed":    true,
}

var allowedVizTypes = map[string]bool{
	"timeseries":         true,
	"baseline_band":      true,
	"daily_heatmap":      true,
	"difference":         true,
	"scatter":            true,
	"correlation_matrix": true,
	"time_lag":           true,
	"event_timeline":     true,
	"range_distribution": true,
	"overnight_cooling":  true,
	"coverage":           true,
	"period_comparison":  true,
}

var allowedHighlights = map[string]bool{
	"":               true,
	"none":           true,
	"above_baseline": true,
	"below_baseline": true,
	"outside_range":  true,
	"spike":          true,
	"drop":           true,
	"gap":            true,
	"overnight":      true,
	"divergence":     true,
}

type analysisSpan struct {
	Start  int64 `json:"start"`
	End    int64 `json:"end"`
	Bucket int64 `json:"bucket"`
	Period int   `json:"period"` // 0 = focus, 1 = baseline
}

type analysisScope struct {
	Start        int64          `json:"start"`
	End          int64          `json:"end"`
	WindowKey    string         `json:"windowKey"`
	Sensors      []string       `json:"sensors"`
	Metrics      []string       `json:"metrics"`
	BaselineMode string         `json:"baselineMode"`
	Baseline     []analysisSpan `json:"baseline"`
	Timezone     string         `json:"timezone"`
	Zone         *time.Location `json:"-"`
	Objective    string         `json:"objective"`
	Question     string         `json:"question"`
	AsOf         int64          `json:"asOf"`
	Gateway      string         `json:"-"`
	GatewayID    int64          `json:"gatewayId,omitempty"`
	Site         string         `json:"-"`
	ReportID     string         `json:"-"`
}

// sameRequest ignores the bounds of preset windows because they follow the clock on every retry.
func (sc analysisScope) sameRequest(other analysisScope) bool {
	if sc.WindowKey != other.WindowKey || sc.BaselineMode != other.BaselineMode ||
		sc.Timezone != other.Timezone || sc.Objective != other.Objective || sc.Question != other.Question ||
		!slices.Equal(sc.Sensors, other.Sensors) || !slices.Equal(sc.Metrics, other.Metrics) {
		return false
	}
	if sc.WindowKey == "custom" && (sc.Start != other.Start || sc.End != other.End) {
		return false
	}
	return sc.BaselineMode != "custom" || slices.Equal(sc.Baseline, other.Baseline)
}

func (sc analysisScope) covers(start, end int64) bool {
	return start >= sc.earliestStart() && end <= sc.latestEnd()
}

// Buckets come from a fixed ladder so that long ranges are decimated to roughly
// bucketTarget rows per sensor instead of growing with their duration.
var bucketLadder = []int64{300, 600, 900, 1800, 3600, 2 * 3600, 3 * 3600, 6 * 3600, 12 * 3600,
	86400, 2 * 86400, 3 * 86400, 7 * 86400, 14 * 86400, 30 * 86400}

const (
	focusBucketTarget    = 64
	baselineBucketTarget = 32
)

func bucketFor(seconds, target int64) int64 {
	for _, b := range bucketLadder {
		if seconds <= b*target {
			return b
		}
	}
	return bucketLadder[len(bucketLadder)-1]
}

func (sc analysisScope) focusBucketSeconds() int64 {
	if w, ok := windows[sc.WindowKey]; ok {
		return w.focusMinutes * 60
	}
	return bucketFor(sc.End-sc.Start, focusBucketTarget)
}

func (sc analysisScope) baselineBucketSeconds() int64 {
	if w, ok := windows[sc.WindowKey]; ok && sc.BaselineMode == "preset" {
		return w.baselineMinutes * 60
	}
	return bucketFor(sc.baselineTotalSeconds(), baselineBucketTarget)
}

func (sc analysisScope) allSpans() []analysisSpan {
	out := make([]analysisSpan, 0, len(sc.Baseline)+1)
	out = append(out, sc.Baseline...)
	out = append(out, analysisSpan{
		Start:  sc.Start,
		End:    sc.End,
		Bucket: sc.focusBucketSeconds(),
		Period: 0,
	})
	return out
}

func (sc analysisScope) baselineTotalSeconds() int64 {
	var total int64
	for _, sp := range sc.Baseline {
		if sp.End > sp.Start {
			total += sp.End - sp.Start
		}
	}
	return total
}

func (sc analysisScope) earliestStart() int64 {
	earliest := sc.Start
	for _, sp := range sc.Baseline {
		if sp.Start < earliest {
			earliest = sp.Start
		}
	}
	return earliest
}

func (sc analysisScope) latestEnd() int64 {
	latest := sc.End
	for _, sp := range sc.Baseline {
		if sp.End > latest {
			latest = sp.End
		}
	}
	return latest
}

func parseTimezone(zoneName string) (string, *time.Location, error) {
	if zoneName == "" {
		zoneName = "UTC"
	}
	if len(zoneName) > 128 || zoneName == "Local" {
		return "", nil, problem{400, "Invalid analysis time zone"}
	}
	zone, err := time.LoadLocation(zoneName)
	if err != nil {
		return "", nil, problem{400, "Invalid analysis time zone"}
	}
	return zoneName, zone, nil
}

func validateObjective(objective, question string) (string, string, error) {
	if objective == "" {
		objective = "overview"
	}
	if !allowedObjectives[objective] {
		return "", "", problem{400, "Invalid analysis objective"}
	}
	question = strings.TrimSpace(question)
	if utf8.RuneCountInString(question) > 1000 {
		return "", "", problem{400, "Custom question must be at most 1000 characters"}
	}
	if objective == "custom" && question == "" {
		return "", "", problem{400, "Enter a question for custom analysis"}
	}
	return objective, question, nil
}

func validateMetricList(list []string) ([]string, error) {
	if len(list) == 0 {
		return []string{"temperature", "humidity", "pressure", "dewPoint"}, nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(list))
	for _, m := range list {
		m = strings.TrimSpace(m)
		if m == "" {
			continue
		}
		if !allowedAnalysisMetrics[m] {
			return nil, problem{400, "Invalid analysis metric"}
		}
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		return []string{"temperature", "humidity", "pressure", "dewPoint"}, nil
	}
	return out, nil
}

func validateSensorIDList(list []string) ([]string, error) {
	if len(list) == 0 {
		return nil, nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(list))
	for _, mac := range list {
		mac = strings.TrimSpace(mac)
		if mac == "" {
			return nil, problem{400, "Invalid sensor identifier"}
		}
		if seen[mac] {
			return nil, problem{400, "Duplicate sensor in selection"}
		}
		seen[mac] = true
		out = append(out, mac)
	}
	return out, nil
}

func buildScopeFromPreset(windowKey, zoneName, objective, question string, sensors, metricList []string, compareMode string, compareStart, compareEnd, now int64) (analysisScope, error) {
	if windowKey == "" {
		windowKey = "week"
	}
	w, ok := windows[windowKey]
	if !ok {
		return analysisScope{}, problem{400, "Invalid window"}
	}
	tzName, zone, err := parseTimezone(zoneName)
	if err != nil {
		return analysisScope{}, err
	}
	obj, q, err := validateObjective(objective, question)
	if err != nil {
		return analysisScope{}, err
	}
	validMetrics, err := validateMetricList(metricList)
	if err != nil {
		return analysisScope{}, err
	}
	validSensors, err := validateSensorIDList(sensors)
	if err != nil {
		return analysisScope{}, err
	}
	if compareMode == "" {
		compareMode = "preset"
	}
	if !allowedCompareModes[compareMode] {
		return analysisScope{}, problem{400, "Invalid comparison mode"}
	}
	start := now - w.hours*3600
	end := now
	sc := analysisScope{
		Start:        start,
		End:          end,
		WindowKey:    windowKey,
		Sensors:      validSensors,
		Metrics:      validMetrics,
		BaselineMode: compareMode,
		Timezone:     tzName,
		Zone:         zone,
		Objective:    obj,
		Question:     q,
		AsOf:         now,
	}
	if compareMode == "preset" {
		for _, sp := range w.spans(now) {
			if sp.period == 1 {
				sc.Baseline = append(sc.Baseline, analysisSpan{Start: sp.start, End: sp.end, Bucket: sp.bucket, Period: 1})
			}
		}
	} else {
		spans, err := buildBaselineSpans(sc, compareMode, compareStart, compareEnd)
		if err != nil {
			return analysisScope{}, err
		}
		sc.Baseline = spans
	}
	return sc, nil
}

func buildCustomScope(start, end int64, sensors, metricList []string, compareMode string, compareStart, compareEnd int64, zoneName, objective, question string, now int64) (analysisScope, error) {
	if start < 0 || end <= start {
		return analysisScope{}, problem{400, "Choose a valid start and end time"}
	}
	if end-start > 366*86400 {
		return analysisScope{}, problem{400, "Choose a range up to 366 days"}
	}
	if end > now+300 {
		return analysisScope{}, problem{400, "Analysis range cannot extend into the future"}
	}
	tzName, zone, err := parseTimezone(zoneName)
	if err != nil {
		return analysisScope{}, err
	}
	obj, q, err := validateObjective(objective, question)
	if err != nil {
		return analysisScope{}, err
	}
	validMetrics, err := validateMetricList(metricList)
	if err != nil {
		return analysisScope{}, err
	}
	validSensors, err := validateSensorIDList(sensors)
	if err != nil {
		return analysisScope{}, err
	}
	if compareMode == "" || compareMode == "preset" {
		compareMode = "previous"
	}
	if !allowedCompareModes[compareMode] {
		return analysisScope{}, problem{400, "Invalid comparison mode"}
	}
	sc := analysisScope{
		Start:        start,
		End:          end,
		WindowKey:    "custom",
		Sensors:      validSensors,
		Metrics:      validMetrics,
		BaselineMode: compareMode,
		Timezone:     tzName,
		Zone:         zone,
		Objective:    obj,
		Question:     q,
		AsOf:         now,
	}
	spans, err := buildBaselineSpans(sc, compareMode, compareStart, compareEnd)
	if err != nil {
		return analysisScope{}, err
	}
	sc.Baseline = spans
	return sc, nil
}

func buildBaselineSpans(sc analysisScope, mode string, customStart, customEnd int64) ([]analysisSpan, error) {
	spans, err := baselineSpans(sc, mode, customStart, customEnd)
	sc.Baseline = spans
	for i := range spans {
		spans[i].Bucket = sc.baselineBucketSeconds()
	}
	return spans, err
}

func baselineSpans(sc analysisScope, mode string, customStart, customEnd int64) ([]analysisSpan, error) {
	dur := sc.End - sc.Start
	switch mode {
	case "none":
		return nil, nil
	case "previous":
		bStart := sc.Start - dur
		if bStart < 0 {
			return nil, nil
		}
		return []analysisSpan{{Start: bStart, End: sc.Start, Period: 1}}, nil
	case "same_days":
		if dur > 86400 {
			return nil, problem{400, "Same period on previous days requires a selection of 24 hours or less"}
		}
		var spans []analysisSpan
		for day := int64(3); day > 0; day-- {
			s, e := sc.Start-day*86400, sc.End-day*86400
			if s >= 0 {
				spans = append(spans, analysisSpan{Start: s, End: e, Period: 1})
			}
		}
		return spans, nil
	case "previous_week":
		s, e := sc.Start-7*86400, sc.End-7*86400
		if s < 0 {
			return nil, nil
		}
		return []analysisSpan{{Start: s, End: e, Period: 1}}, nil
	case "custom":
		if customStart < 0 || customEnd <= customStart || customEnd-customStart > 366*86400 {
			return nil, problem{400, "Choose a valid comparison range up to 366 days"}
		}
		if customEnd > sc.AsOf+300 {
			return nil, problem{400, "Comparison range cannot extend into the future"}
		}
		return []analysisSpan{{Start: customStart, End: customEnd, Period: 1}}, nil
	default:
		return nil, problem{400, "Invalid comparison mode"}
	}
}

// sensorRef binds a report-local sensor identifier (s1, s2, ...) to an authoritative sensor.
type sensorRef struct {
	ID               string   `json:"id"`
	Mac              string   `json:"mac"`
	Name             string   `json:"name"`
	Label            string   `json:"label"`
	Position         int64    `json:"position"`
	Description      string   `json:"description,omitempty"`
	TempMin          *float64 `json:"tempMin,omitempty"`
	TempMax          *float64 `json:"tempMax,omitempty"`
	HumidityMin      *float64 `json:"humidityMin,omitempty"`
	HumidityMax      *float64 `json:"humidityMax,omitempty"`
	MovementExpected *bool    `json:"movementExpected,omitempty"`
	Ownership        string   `json:"ownership,omitempty"`
	role             string   // outdoor, indoor or blank; never sent to the model
}

func makeSensorRef(id string, s db.Sensor, role string) sensorRef {
	ref := sensorRef{
		ID:          id,
		Mac:         s.Mac,
		Name:        s.Name,
		Label:       strings.TrimSpace(s.Name + " [" + s.Mac + "]"),
		Position:    s.Position,
		role:        role,
		Description: s.Description,
	}
	if s.TempMin.Valid {
		v := s.TempMin.Float64
		ref.TempMin = &v
	}
	if s.TempMax.Valid {
		v := s.TempMax.Float64
		ref.TempMax = &v
	}
	if s.HumidityMin.Valid {
		v := s.HumidityMin.Float64
		ref.HumidityMin = &v
	}
	if s.HumidityMax.Valid {
		v := s.HumidityMax.Float64
		ref.HumidityMax = &v
	}
	if s.MovementExpected.Valid {
		v := s.MovementExpected.Bool
		ref.MovementExpected = &v
	}
	return ref
}

func (r sensorRef) displayName() string {
	if r.Name != "" {
		return r.Name
	}
	return r.Mac
}

func (r sensorRef) isOutdoor() bool { return r.role == pickOutdoor }

func (r sensorRef) isIndoor() bool { return r.role == pickIndoor }

// evidenceItem is a server-computed, report-local piece of evidence referenced by ID (e1, e2, ...).
type evidenceItem struct {
	ID           string   `json:"id"`
	Kind         string   `json:"kind"`
	Sensors      []string `json:"sensors"`    // report-local IDs (s1, s2)
	SensorMACs   []string `json:"sensorMacs"` // authoritative MACs
	Metric       string   `json:"metric"`
	Start        int64    `json:"start"`
	End          int64    `json:"end"`
	Marker       *int64   `json:"marker,omitempty"`
	CompareStart *int64   `json:"compareStart,omitempty"`
	CompareEnd   *int64   `json:"compareEnd,omitempty"`
	Value        float64  `json:"value"`
	Unit         string   `json:"unit"`
	Summary      string   `json:"summary"`
	Occurrences  int      `json:"occurrences,omitempty"`
	inline       bool
}

// exploreTarget is a validated navigation target delivered to the frontend.
type exploreTarget struct {
	Sensors      []string `json:"sensors"`
	Metric       string   `json:"metric"`
	Start        int64    `json:"start"`
	End          int64    `json:"end"`
	CompareStart *int64   `json:"compareStart,omitempty"`
	CompareEnd   *int64   `json:"compareEnd,omitempty"`
	Marker       *int64   `json:"marker,omitempty"`
	Occurrences  int      `json:"occurrences,omitempty"`
}

// visualizationSpec is the model's request for a visualization, validated and resolved to real MACs.
type visualizationSpec struct {
	Type            string   `json:"type"`
	Metric          string   `json:"metric"`
	SecondaryMetric *string  `json:"secondaryMetric,omitempty"`
	Sensors         []string `json:"sensors"` // resolved to real MACs on response
	EvidenceIDs     []string `json:"evidenceIds,omitempty"`
	Title           string   `json:"title"`
	Highlight       string   `json:"highlight,omitempty"`
}

// rawVisualizationSpec is decoded directly from the AI JSON output (with report-local sensor IDs).
type rawVisualizationSpec struct {
	Type            string   `json:"type"`
	Metric          string   `json:"metric"`
	SecondaryMetric *string  `json:"secondary_metric"`
	Sensors         []string `json:"sensors"`
	EvidenceIDs     []string `json:"evidence_ids"`
	Title           string   `json:"title"`
	Highlight       *string  `json:"highlight"`
}

type evidenceRegistry struct {
	items []evidenceItem
	byID  map[string]evidenceItem
}

func newEvidenceRegistry() *evidenceRegistry {
	return &evidenceRegistry{byID: map[string]evidenceItem{}}
}

// addInline registers evidence whose id is printed on the row it summarizes,
// so the evidence_index does not need to repeat it.
func (reg *evidenceRegistry) addInline(item evidenceItem) string {
	item.inline = true
	return reg.add(item)
}

// cited keeps only the evidence referenced by findings, in registration order.
func (reg *evidenceRegistry) cited(findings []finding) []evidenceItem {
	used := map[string]bool{}
	for _, f := range findings {
		for _, id := range f.EvidenceIDs {
			used[id] = true
		}
		if f.Visualization != nil {
			for _, id := range f.Visualization.EvidenceIDs {
				used[id] = true
			}
		}
	}
	out := []evidenceItem{}
	for _, item := range reg.items {
		if used[item.ID] {
			out = append(out, item)
		}
	}
	return out
}

func (reg *evidenceRegistry) add(item evidenceItem) string {
	id := fmt.Sprintf("e%d", len(reg.items)+1)
	item.ID = id
	reg.items = append(reg.items, item)
	reg.byID[id] = item
	return id
}

// resolveExploreTarget builds a validated Explore navigation target from validated evidence IDs.
func resolveExploreTarget(evidenceIDs []string, reg *evidenceRegistry, scope analysisScope, allowedMACs map[string]bool) (*exploreTarget, []string) {
	if len(evidenceIDs) == 0 || reg == nil {
		return nil, nil
	}
	var validIDs []string
	var sensorMACs []string
	seenMAC := map[string]bool{}
	var metric string
	var start, end int64
	var cmpStart, cmpEnd, marker *int64
	occurrences := 0

	for _, id := range evidenceIDs {
		ev, ok := reg.byID[id]
		if !ok {
			continue
		}
		// Ensure every sensor referenced by this evidence is still visible and in scope.
		allVisible := len(ev.SensorMACs) > 0
		for _, mac := range ev.SensorMACs {
			if !allowedMACs[mac] {
				allVisible = false
				break
			}
		}
		if !allVisible {
			continue
		}
		validIDs = append(validIDs, id)
		for _, mac := range ev.SensorMACs {
			if !seenMAC[mac] {
				seenMAC[mac] = true
				sensorMACs = append(sensorMACs, mac)
			}
		}
		if metric == "" && allowedAnalysisMetrics[ev.Metric] {
			metric = ev.Metric
		}
		if start == 0 || (ev.Start > 0 && ev.Start < start) {
			start = ev.Start
		}
		if ev.End > end {
			end = ev.End
		}
		if marker == nil && ev.Marker != nil {
			m := *ev.Marker
			marker = &m
		}
		if cmpStart == nil && ev.CompareStart != nil && ev.CompareEnd != nil {
			cs, ce := *ev.CompareStart, *ev.CompareEnd
			cmpStart, cmpEnd = &cs, &ce
		}
		if ev.Occurrences > occurrences {
			occurrences = ev.Occurrences
		}
	}
	if len(validIDs) == 0 || len(sensorMACs) == 0 {
		return nil, nil
	}
	if metric == "" {
		metric = "temperature"
	}
	// Clamp or fallback time bounds to the analysis scope with slight breathing room for short events.
	if start <= 0 || end <= start {
		start = scope.Start
		end = scope.End
	}
	if end-start < 1800 {
		pad := int64(1800)
		start = max(scope.Start, start-pad)
		end = min(scope.End, end+pad)
		if end <= start {
			start = scope.Start
			end = scope.End
		}
	}
	if marker != nil && (*marker < start || *marker > end) {
		marker = nil
	}
	if cmpStart == nil && len(scope.Baseline) == 1 && start == scope.Start && end == scope.End {
		cs, ce := scope.Baseline[0].Start, scope.Baseline[0].End
		cmpStart, cmpEnd = &cs, &ce
	}
	return &exploreTarget{
		Sensors:      sensorMACs,
		Metric:       metric,
		Start:        start,
		End:          end,
		CompareStart: cmpStart,
		CompareEnd:   cmpEnd,
		Marker:       marker,
		Occurrences:  occurrences,
	}, validIDs
}

// resolveVisualizationSpec validates a model visualization request against allowlists and scope.
func resolveVisualizationSpec(raw *rawVisualizationSpec, sensorByID map[string]sensorRef, reg *evidenceRegistry, allowedMACs map[string]bool) *visualizationSpec {
	if raw == nil {
		return nil
	}
	if !allowedVizTypes[raw.Type] {
		return nil
	}
	metric := raw.Metric
	if !allowedAnalysisMetrics[metric] {
		if raw.Type == "coverage" || raw.Type == "event_timeline" {
			metric = "temperature"
		} else {
			return nil
		}
	}
	var secondary *string
	if raw.SecondaryMetric != nil && *raw.SecondaryMetric != "" {
		if !allowedAnalysisMetrics[*raw.SecondaryMetric] {
			return nil
		}
		s := *raw.SecondaryMetric
		secondary = &s
	}
	highlight := ""
	if raw.Highlight != nil {
		if !allowedHighlights[*raw.Highlight] {
			return nil
		}
		highlight = *raw.Highlight
	}
	var resolvedMACs []string
	seen := map[string]bool{}
	for _, sid := range raw.Sensors {
		ref, ok := sensorByID[sid]
		if !ok || !allowedMACs[ref.Mac] {
			continue
		}
		if !seen[ref.Mac] {
			seen[ref.Mac] = true
			resolvedMACs = append(resolvedMACs, ref.Mac)
		}
	}
	var validEvIDs []string
	for _, eid := range raw.EvidenceIDs {
		if ev, ok := reg.byID[eid]; ok {
			validEvIDs = append(validEvIDs, eid)
			if len(resolvedMACs) == 0 {
				for _, mac := range ev.SensorMACs {
					if allowedMACs[mac] && !seen[mac] {
						seen[mac] = true
						resolvedMACs = append(resolvedMACs, mac)
					}
				}
			}
		}
	}
	// Pairwise charts need at least 2 sensors (except scatter which can compare 2 metrics on 1 sensor).
	if (raw.Type == "difference" || raw.Type == "time_lag") && len(resolvedMACs) < 2 {
		return nil
	}
	if raw.Type == "scatter" && len(resolvedMACs) == 0 {
		return nil
	}
	if raw.Type == "scatter" && len(resolvedMACs) == 1 && (secondary == nil || *secondary == metric) {
		return nil
	}
	if len(resolvedMACs) == 0 && raw.Type != "correlation_matrix" && raw.Type != "coverage" && raw.Type != "event_timeline" && raw.Type != "range_distribution" && raw.Type != "period_comparison" {
		return nil
	}
	title := strings.TrimSpace(raw.Title)
	if title == "" {
		title = strings.ReplaceAll(raw.Type, "_", " ")
	}
	if utf8.RuneCountInString(title) > 120 {
		title = string([]rune(title)[:120])
	}
	return &visualizationSpec{
		Type:            raw.Type,
		Metric:          metric,
		SecondaryMetric: secondary,
		Sensors:         resolvedMACs,
		EvidenceIDs:     validEvIDs,
		Title:           title,
		Highlight:       highlight,
	}
}

// loadScopeSensors resolves visible sensors within a read snapshot transaction.
// If scope.ReportID is set, exactly the sensors of that saved report are eligible, wherever they are now.
// Otherwise, if scope.Gateway is non-empty, only sensors belonging to that gateway are eligible.
// If scope.Sensors is non-empty, every requested sensor must exist and be visible (not hidden),
// and the request order is kept because directional charts (difference, time lag, scatter) depend on it.
func loadScopeSensors(ctx context.Context, tx *sql.Tx, q *db.Queries, scope analysisScope) ([]db.Sensor, error) {
	var (
		all []db.Sensor
		err error
	)
	if scope.Gateway != "" && scope.ReportID == "" {
		all, err = q.SensorsByGateway(ctx, scope.Gateway)
	} else {
		all, err = q.Sensors(ctx)
	}
	if err != nil {
		return nil, err
	}
	if scope.ReportID != "" {
		inReport, err := reportSensorMACs(ctx, tx, scope.ReportID)
		if err != nil {
			return nil, err
		}
		all = slices.DeleteFunc(all, func(s db.Sensor) bool { return !inReport[s.Mac] })
	}
	byMAC := make(map[string]db.Sensor, len(all))
	var visible []db.Sensor
	for _, s := range all {
		byMAC[s.Mac] = s
		if !s.Hidden {
			visible = append(visible, s)
		}
	}
	if len(scope.Sensors) == 0 {
		return visible, nil
	}
	selected := make([]db.Sensor, 0, len(scope.Sensors))
	for _, mac := range scope.Sensors {
		s, ok := byMAC[mac]
		if !ok || s.Hidden {
			return nil, problem{400, "Selected sensor is unavailable or hidden"}
		}
		selected = append(selected, s)
	}
	return selected, nil
}

func reportSensorMACs(ctx context.Context, tx *sql.Tx, reportID string) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, "SELECT mac FROM analysis_report_sensors WHERE report_id = ?", reportID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	macs := map[string]bool{}
	for rows.Next() {
		var mac string
		if err := rows.Scan(&mac); err != nil {
			return nil, err
		}
		macs[mac] = true
	}
	return macs, rows.Err()
}

// beginReadSnapshot starts a read-only SQLite transaction for a consistent snapshot.
func (s *store) beginReadSnapshot(ctx context.Context) (*sql.Tx, error) {
	return s.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
}

func round1(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*10) / 10
}

func round2(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*100) / 100
}
