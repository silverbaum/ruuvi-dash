// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/silverbaum/ruuvi-dash/internal/db"
)

type savedReportSummary struct {
	ID              string   `json:"id"`
	CreatedAt       int64    `json:"createdAt"`
	FocusStart      int64    `json:"focusStart"`
	FocusEnd        int64    `json:"focusEnd"`
	Timezone        string   `json:"timezone"`
	Objective       string   `json:"objective"`
	Question        string   `json:"question,omitempty"`
	WindowKey       string   `json:"windowKey"`
	Model           string   `json:"model"`
	ReasoningEffort string   `json:"reasoningEffort"`
	Analysis        string   `json:"analysis"`
	SensorCount     int64    `json:"sensorCount"`
	Sensors         []string `json:"sensors"`
	NoteworthyCount int64    `json:"noteworthyCount"`
	UnusualCount    int64    `json:"unusualCount"`
	PositiveCount   int64    `json:"positiveCount"`
	Deviation       bool     `json:"deviation"`
}

type savedReportDetail struct {
	insight
	CreatedAt   int64          `json:"createdAt"`
	DataExpired bool           `json:"dataExpired"`
	Snapshot    reportSnapshot `json:"snapshot"`
}

var (
	reportSourceChanged = problem{409, "A sensor or gateway in this analysis was hidden, moved or removed. Run the analysis again."}
	requestIDReused     = problem{409, "This request identifier was already used for another analysis"}
)

// reportGateway returns the address behind a scope's gateway ID. A gateway that was removed
// and added again has a new ID, so reports built before the removal no longer match.
func reportGateway(ctx context.Context, q *db.Queries, scope analysisScope) (string, error) {
	if scope.GatewayID <= 0 {
		return "", reportSourceChanged
	}
	gw, err := q.GatewayByID(ctx, scope.GatewayID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", reportSourceChanged
	}
	return gw.Mac, err
}

func checkReportSensors(ctx context.Context, q *db.Queries, gateway string, refs []sensorRef) error {
	sensors, err := q.SensorsByGateway(ctx, gateway)
	if err != nil {
		return err
	}
	eligible := make(map[string]string, len(sensors))
	for _, sn := range sensors {
		if !sn.Hidden {
			eligible[sn.Mac] = sn.Ownership
		}
	}
	for _, ref := range refs {
		if ownership, ok := eligible[ref.Mac]; !ok || ownership != ref.Ownership {
			return reportSourceChanged
		}
	}
	return nil
}

// inferLegacyReportScope assigns a report generated before gateway IDs and sensor
// ownership were recorded. Every referenced sensor must still be visible and on
// the same configured gateway.
func inferLegacyReportScope(ctx context.Context, q *db.Queries, rep *insight) error {
	if len(rep.Sensors) == 0 {
		return reportSourceChanged
	}
	sensors, err := q.Sensors(ctx)
	if err != nil {
		return err
	}
	byMac := make(map[string]db.Sensor, len(sensors))
	for _, sn := range sensors {
		byMac[sn.Mac] = sn
	}
	gateway := ""
	for i := range rep.Sensors {
		ref := &rep.Sensors[i]
		sn, ok := byMac[ref.Mac]
		if !ok || sn.Hidden || sn.Gateway == "" {
			return reportSourceChanged
		}
		if gateway == "" {
			gateway = sn.Gateway
		} else if gateway != sn.Gateway {
			return reportSourceChanged
		}
		if ref.Ownership == "" {
			ref.Ownership = sn.Ownership
		} else if ref.Ownership != sn.Ownership {
			return reportSourceChanged
		}
	}
	gw, err := q.GatewayByMac(ctx, gateway)
	if errors.Is(err, sql.ErrNoRows) {
		return reportSourceChanged
	}
	if err != nil {
		return err
	}
	rep.Scope.Gateway = gw.Mac
	rep.Scope.GatewayID = gw.ID
	return nil
}

func (s *store) checkReportSource(ctx context.Context, rep analysisReport) error {
	tx, err := s.beginReadSnapshot(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.WithTx(tx)
	gateway, err := reportGateway(ctx, q, rep.scope)
	if err != nil {
		return err
	}
	return checkReportSensors(ctx, q, gateway, rep.sensors)
}

// saveAnalysisReport persists a validated report and all contributing sensors atomically.
// Saving the same report again returns the stored ID.
func (s *store) saveAnalysisReport(ctx context.Context, rep insight, snap reportSnapshot) (string, error) {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	q := s.WithTx(tx)

	if rep.Scope.GatewayID > 0 {
		if rep.Scope.Gateway, err = reportGateway(ctx, q, rep.Scope); err != nil {
			return "", err
		}
	} else if err := inferLegacyReportScope(ctx, q, &rep); err != nil {
		return "", err
	}
	if rep.RequestID == "" {
		rep.RequestID = newID()
	}
	existing, ok, err := findReportByRequestID(ctx, tx, rep.RequestID, rep.Scope)
	if err != nil {
		return "", err
	}
	if ok {
		if existing.AsOf != rep.AsOf {
			return "", requestIDReused
		}
		return existing.ID, nil
	}
	if err := checkReportSensors(ctx, q, rep.Scope.Gateway, rep.Sensors); err != nil {
		return "", err
	}

	id := newID()
	rep.ID = id
	rep.Saved = true
	rep.SaveError = ""

	baselineJSON, err := json.Marshal(map[string]any{
		"mode":  rep.Scope.BaselineMode,
		"spans": rep.Scope.Baseline,
	})
	if err != nil {
		return "", err
	}
	reportJSON, err := json.Marshal(rep)
	if err != nil {
		return "", err
	}
	covJSON, err := json.Marshal(rep.Coverage)
	if err != nil {
		return "", err
	}
	var vizSpecs []*visualizationSpec
	var noteworthy, unusual, positive int64
	for _, f := range rep.Findings {
		switch f.Importance {
		case "unusual":
			unusual++
		case "noteworthy":
			noteworthy++
		case "positive":
			positive++
		}
		if f.Visualization != nil {
			vizSpecs = append(vizSpecs, f.Visualization)
		}
	}
	vizJSON, err := json.Marshal(vizSpecs)
	if err != nil {
		return "", err
	}
	evJSON, err := json.Marshal(snap)
	if err != nil {
		return "", err
	}

	err = q.InsertAnalysisReport(ctx, db.InsertAnalysisReportParams{
		ID:                 id,
		CreatedAt:          rep.AsOf,
		FocusStart:         rep.Scope.Start,
		FocusEnd:           rep.Scope.End,
		BaselineJson:       string(baselineJSON),
		Timezone:           rep.Timezone,
		Objective:          rep.Scope.Objective,
		Question:           rep.Scope.Question,
		WindowKey:          rep.Scope.WindowKey,
		Model:              rep.Model,
		ReasoningEffort:    rep.ReasoningEffort,
		PromptVersion:      rep.PromptVersion,
		SchemaVersion:      int64(rep.SchemaVersion),
		StatsVersion:       int64(rep.StatsVersion),
		ReportJson:         string(reportJSON),
		CoverageJson:       string(covJSON),
		VisualizationsJson: string(vizJSON),
		EvidenceJson:       string(evJSON),
		RequestID:          rep.RequestID,
		NoteworthyCount:    noteworthy,
		UnusualCount:       unusual,
		PositiveCount:      positive,
		SensorCount:        int64(len(rep.Sensors)),
		Gateway:            rep.Scope.Gateway,
	})
	if err != nil {
		return "", err
	}
	for _, sr := range rep.Sensors {
		if err := q.InsertAnalysisReportSensor(ctx, db.InsertAnalysisReportSensorParams{
			ReportID:    id,
			Mac:         sr.Mac,
			SensorLabel: sr.displayName(),
		}); err != nil {
			return "", err
		}
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return id, nil
}

const visibleReportFilterSQL = `NOT r.invalidated
  AND NOT EXISTS (
      SELECT 1 FROM analysis_report_sensors ars
      LEFT JOIN sensors s ON s.mac = ars.mac
      WHERE ars.report_id = r.id AND (s.mac IS NULL OR s.hidden)
  )`

// findReportByRequestID returns the stored report when a request is repeated. An identifier that
// belongs to another gateway, another request or a report that is no longer visible is refused.
func findReportByRequestID(ctx context.Context, conn db.DBTX, reqID string, scope analysisScope) (insight, bool, error) {
	var id string
	var payload sql.NullString
	err := conn.QueryRowContext(ctx, `SELECT r.id,
 CASE WHEN r.gateway = ? AND `+visibleReportFilterSQL+` THEN r.report_json END
 FROM analysis_reports r WHERE r.request_id = ?`, scope.Gateway, reqID).Scan(&id, &payload)
	if errors.Is(err, sql.ErrNoRows) {
		return insight{}, false, nil
	}
	if err != nil {
		return insight{}, false, err
	}
	if !payload.Valid {
		return insight{}, false, requestIDReused
	}
	var rep insight
	if err := json.Unmarshal([]byte(payload.String), &rep); err != nil {
		return insight{}, false, err
	}
	// Older reports only recorded the address, already checked above.
	if (rep.Scope.GatewayID != 0 && rep.Scope.GatewayID != scope.GatewayID) || !rep.Scope.sameRequest(scope) {
		return insight{}, false, requestIDReused
	}
	rep.ID = id
	rep.Saved = true
	rep.Scope.Gateway = scope.Gateway
	return rep, true, nil
}

func (s *store) getVisibleReport(ctx context.Context, id string) (savedReportDetail, error) {
	var row db.AnalysisReport
	err := s.QueryRowContext(ctx, `SELECT r.id, r.created_at, r.focus_start, r.focus_end,
 r.report_json, r.evidence_json, r.gateway
 FROM analysis_reports r WHERE r.id = ? AND `+visibleReportFilterSQL, id).Scan(
		&row.ID, &row.CreatedAt, &row.FocusStart, &row.FocusEnd, &row.ReportJson, &row.EvidenceJson, &row.Gateway,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return savedReportDetail{}, problem{404, "Analysis report not found"}
	}
	if err != nil {
		return savedReportDetail{}, err
	}
	var rep insight
	if err := json.Unmarshal([]byte(row.ReportJson), &rep); err != nil {
		return savedReportDetail{}, err
	}
	rep.ID = row.ID
	rep.Saved = true
	rep.Scope.Gateway = row.Gateway
	var snap reportSnapshot
	_ = json.Unmarshal([]byte(row.EvidenceJson), &snap)

	// Check whether underlying raw readings for the analyzed period are still retained.
	var retained bool
	if err := s.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM readings WHERE mac IN (
  SELECT mac FROM analysis_report_sensors WHERE report_id = ?
 ) AND measured BETWEEN ? AND ?)`, row.ID, row.FocusStart, row.FocusEnd).Scan(&retained); err != nil {
		return savedReportDetail{}, err
	}

	return savedReportDetail{
		insight:     rep,
		CreatedAt:   row.CreatedAt,
		DataExpired: !retained,
		Snapshot:    snap,
	}, nil
}

// listReportsHandler handles GET /api/analysis/reports (admin only, paginated & filterable).
func (a *app) listReportsHandler(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	limit := 20
	if v, err := strconv.Atoi(q.Get("limit")); err == nil && v >= 1 && v <= 100 {
		limit = v
	}
	offset := 0
	if v, err := strconv.Atoi(q.Get("offset")); err == nil && v >= 0 {
		offset = v
	}

	where := []string{visibleReportFilterSQL}
	var args []any

	if q.Get("legacy") == "true" {
		if q.Has("gateway") {
			return problem{400, "Legacy reports have no gateway"}
		}
		where = append(where, "r.gateway = ''")
	} else {
		gw, err := a.resolveGateway(r.Context(), r, true)
		if err != nil {
			return err
		}
		where = append(where, "r.gateway != '' AND r.gateway = ?")
		args = append(args, gw.mac)
	}

	if obj := strings.TrimSpace(q.Get("objective")); obj != "" {
		if !allowedObjectives[obj] {
			return problem{400, "Invalid objective filter"}
		}
		where = append(where, "r.objective = ?")
		args = append(args, obj)
	}
	if win := strings.TrimSpace(q.Get("window")); win != "" {
		where = append(where, "r.window_key = ?")
		args = append(args, win)
	}
	if mac := strings.TrimSpace(q.Get("sensor")); mac != "" {
		where = append(where, "EXISTS (SELECT 1 FROM analysis_report_sensors f WHERE f.report_id = r.id AND f.mac = ?)")
		args = append(args, mac)
	}
	if imp := strings.TrimSpace(q.Get("importance")); imp != "" {
		switch imp {
		case "unusual":
			where = append(where, "r.unusual_count > 0")
		case "noteworthy":
			where = append(where, "r.noteworthy_count > 0")
		case "positive":
			where = append(where, "r.positive_count > 0")
		default:
			return problem{400, "Invalid importance filter"}
		}
	}
	if from, err := strconv.ParseInt(q.Get("from"), 10, 64); err == nil && from > 0 {
		where = append(where, "r.created_at >= ?")
		args = append(args, from)
	}
	if to, err := strconv.ParseInt(q.Get("to"), 10, 64); err == nil && to > 0 {
		where = append(where, "r.created_at <= ?")
		args = append(args, to)
	}
	if search := strings.TrimSpace(q.Get("q")); search != "" {
		like := "%" + search + "%"
		where = append(where, "(r.report_json LIKE ? OR r.question LIKE ?)")
		args = append(args, like, like)
	}

	clause := strings.Join(where, " AND ")
	var total int64
	if err := a.QueryRowContext(r.Context(), "SELECT count(*) FROM analysis_reports r WHERE "+clause, args...).Scan(&total); err != nil {
		return err
	}

	queryArgs := append(append([]any{}, args...), limit, offset)
	rows, err := a.QueryContext(r.Context(), `SELECT r.id, r.created_at, r.focus_start, r.focus_end, r.timezone, r.objective,
 r.question, r.window_key, r.model, r.reasoning_effort, r.report_json, r.sensor_count,
 r.noteworthy_count, r.unusual_count, r.positive_count
 FROM analysis_reports r WHERE `+clause+` ORDER BY r.created_at DESC LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return err
	}
	defer rows.Close()

	items := make([]savedReportSummary, 0)
	for rows.Next() {
		var item savedReportSummary
		var reportJSON string
		if err := rows.Scan(
			&item.ID, &item.CreatedAt, &item.FocusStart, &item.FocusEnd, &item.Timezone, &item.Objective,
			&item.Question, &item.WindowKey, &item.Model, &item.ReasoningEffort, &reportJSON,
			&item.SensorCount, &item.NoteworthyCount, &item.UnusualCount, &item.PositiveCount,
		); err != nil {
			return err
		}
		var rep insight
		if json.Unmarshal([]byte(reportJSON), &rep) == nil {
			item.Analysis = rep.Analysis
			item.Deviation = rep.Deviation
			for _, sr := range rep.Sensors {
				item.Sensors = append(item.Sensors, sr.displayName())
			}
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return respond(w, map[string]any{
		"items":  items,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

func (a *app) getReportHandler(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if id == "" {
		return problem{400, "Missing report ID"}
	}
	detail, err := a.getVisibleReport(r.Context(), id)
	if err != nil {
		return err
	}
	return respond(w, detail)
}

// saveReportHandler lets an admin explicitly save an unsaved report (or retry after DB error)
// without re-running a billable OpenAI request.
func (a *app) saveReportHandler(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Report   insight        `json:"report"`
		Snapshot reportSnapshot `json:"snapshot"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if !body.Report.valid() || len(body.Report.Sensors) == 0 {
		return problem{400, "Invalid analysis report"}
	}
	var err error
	if body.Report.RequestID, err = cleanRequestID(body.Report.RequestID); err != nil {
		return err
	}
	id, err := a.saveAnalysisReport(r.Context(), body.Report, body.Snapshot)
	if err != nil {
		return err
	}
	return respond(w, map[string]any{"id": id, "saved": true})
}

func (a *app) deleteReportHandler(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if id == "" {
		return problem{400, "Missing report ID"}
	}
	n, err := a.DeleteAnalysisReport(r.Context(), id)
	if err != nil {
		return err
	}
	if n == 0 {
		return problem{404, "Analysis report not found"}
	}
	return respond(w, map[string]bool{"ok": true})
}

func (a *app) pruneReportsHandler(w http.ResponseWriter, r *http.Request) error {
	var x struct {
		Before  int64 `json:"before"`
		Confirm bool  `json:"confirm"`
	}
	if err := decode(r, &x); err != nil {
		return err
	}
	if x.Before <= 0 || x.Before > time.Now().Unix() {
		return problem{400, "Choose a past cutoff"}
	}
	if !x.Confirm {
		n, err := a.PreviewPruneAnalysisReports(r.Context(), x.Before)
		if err != nil {
			return err
		}
		return respond(w, map[string]int64{"count": n})
	}
	n, err := a.PruneAnalysisReports(r.Context(), x.Before)
	if err != nil {
		return err
	}
	return respond(w, map[string]int64{"count": n})
}

// ---- Phase 3.19: Comparing Saved Analyses ----

type sensorCompareDiff struct {
	Mac               string   `json:"mac"`
	Label             string   `json:"label"`
	TempMeanA         *float64 `json:"tempMeanA,omitempty"`
	TempMeanB         *float64 `json:"tempMeanB,omitempty"`
	TempMeanDelta     *float64 `json:"tempMeanDelta,omitempty"`
	TempSDA           *float64 `json:"tempSdA,omitempty"`
	TempSDB           *float64 `json:"tempSdB,omitempty"`
	TempSDDelta       *float64 `json:"tempSdDelta,omitempty"`
	HumMeanA          *float64 `json:"humMeanA,omitempty"`
	HumMeanB          *float64 `json:"humMeanB,omitempty"`
	HumMeanDelta      *float64 `json:"humMeanDelta,omitempty"`
	OvernightA        *float64 `json:"overnightA,omitempty"`
	OvernightB        *float64 `json:"overnightB,omitempty"`
	OvernightDelta    *float64 `json:"overnightDelta,omitempty"`
	TempOutsidePctA   *float64 `json:"tempOutsidePctA,omitempty"`
	TempOutsidePctB   *float64 `json:"tempOutsidePctB,omitempty"`
	HumOutsidePctA    *float64 `json:"humOutsidePctA,omitempty"`
	HumOutsidePctB    *float64 `json:"humOutsidePctB,omitempty"`
	EventsPerDayA     float64  `json:"eventsPerDayA"`
	EventsPerDayB     float64  `json:"eventsPerDayB"`
	EventsPerDayDelta float64  `json:"eventsPerDayDelta"`
	CoverageA         float64  `json:"coverageA"`
	CoverageB         float64  `json:"coverageB"`
	CoverageDelta     float64  `json:"coverageDelta"`
}

type reportComparisonResult struct {
	ReportA       savedReportDetail   `json:"reportA"`
	ReportB       savedReportDetail   `json:"reportB"`
	Compatible    bool                `json:"compatible"`
	Warnings      []string            `json:"warnings"`
	SharedSensors []sensorCompareDiff `json:"sharedSensors"`
	OnlyInA       []string            `json:"onlyInA"`
	OnlyInB       []string            `json:"onlyInB"`
	FindingDiffs  []findingDiffItem   `json:"findingDiffs"`
}

type findingDiffItem struct {
	Category string `json:"category"`
	Sensor   string `json:"sensor"`
	Status   string `json:"status"` // persistent, new_in_b, resolved_from_a
	TitleA   string `json:"titleA,omitempty"`
	TitleB   string `json:"titleB,omitempty"`
}

func buildReportComparison(a, b savedReportDetail) reportComparisonResult {
	res := reportComparisonResult{
		ReportA:    a,
		ReportB:    b,
		Compatible: true,
		Warnings:   []string{},
	}
	durA := max(int64(1), a.Scope.End-a.Scope.Start)
	durB := max(int64(1), b.Scope.End-b.Scope.Start)
	ratio := float64(max(durA, durB)) / float64(min(durA, durB))
	if ratio > 1.5 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("Analysis durations differ (%.1fh vs %.1fh); event rates are normalized per covered day.", float64(durA)/3600, float64(durB)/3600))
	}
	if a.StatsVersion != b.StatsVersion {
		res.Warnings = append(res.Warnings, "Reports were calculated with different statistics versions.")
	}
	if a.Snapshot.RecordOnChange != b.Snapshot.RecordOnChange {
		res.Warnings = append(res.Warnings, "Recording mode differed between these reports.")
	}

	mapA := map[string]sensorSnapshot{}
	for _, s := range a.Snapshot.Sensors {
		mapA[s.Mac] = s
	}
	mapB := map[string]sensorSnapshot{}
	for _, s := range b.Snapshot.Sensors {
		mapB[s.Mac] = s
	}

	optDelta := func(x, y *float64) *float64 {
		if x == nil || y == nil {
			return nil
		}
		d := round2(*y - *x)
		return &d
	}
	eventsRate := func(s sensorSnapshot) float64 {
		total := 0
		for _, c := range s.EventCounts {
			total += c
		}
		if s.CoveredSeconds <= 0 {
			return 0
		}
		return round1(float64(total) * 86400 / float64(s.CoveredSeconds))
	}

	for _, sa := range a.Snapshot.Sensors {
		sb, ok := mapB[sa.Mac]
		if !ok {
			res.OnlyInA = append(res.OnlyInA, sa.Label)
			continue
		}
		if sa.FocusCoverage < 50 || sb.FocusCoverage < 50 {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s has low coverage in one of the reports (%.1f%% vs %.1f%%).", sa.Label, sa.FocusCoverage, sb.FocusCoverage))
		}
		diff := sensorCompareDiff{
			Mac:            sa.Mac,
			Label:          sa.Label,
			TempMeanA:      sa.Focus["temperature"].Mean,
			TempMeanB:      sb.Focus["temperature"].Mean,
			TempMeanDelta:  optDelta(sa.Focus["temperature"].Mean, sb.Focus["temperature"].Mean),
			TempSDA:        sa.Focus["temperature"].SD,
			TempSDB:        sb.Focus["temperature"].SD,
			TempSDDelta:    optDelta(sa.Focus["temperature"].SD, sb.Focus["temperature"].SD),
			HumMeanA:       sa.Focus["humidity"].Mean,
			HumMeanB:       sb.Focus["humidity"].Mean,
			HumMeanDelta:   optDelta(sa.Focus["humidity"].Mean, sb.Focus["humidity"].Mean),
			OvernightA:     sa.OvernightMean,
			OvernightB:     sb.OvernightMean,
			OvernightDelta: optDelta(sa.OvernightMean, sb.OvernightMean),
			EventsPerDayA:  eventsRate(sa),
			EventsPerDayB:  eventsRate(sb),
			CoverageA:      sa.FocusCoverage,
			CoverageB:      sb.FocusCoverage,
			CoverageDelta:  round1(sb.FocusCoverage - sa.FocusCoverage),
		}
		diff.EventsPerDayDelta = round1(diff.EventsPerDayB - diff.EventsPerDayA)
		if sa.TempRange != nil {
			v := sa.TempRange.PctOutsideCovered
			diff.TempOutsidePctA = &v
		}
		if sb.TempRange != nil {
			v := sb.TempRange.PctOutsideCovered
			diff.TempOutsidePctB = &v
		}
		if sa.HumidityRange != nil {
			v := sa.HumidityRange.PctOutsideCovered
			diff.HumOutsidePctA = &v
		}
		if sb.HumidityRange != nil {
			v := sb.HumidityRange.PctOutsideCovered
			diff.HumOutsidePctB = &v
		}
		res.SharedSensors = append(res.SharedSensors, diff)
	}
	for _, sb := range b.Snapshot.Sensors {
		if _, ok := mapA[sb.Mac]; !ok {
			res.OnlyInB = append(res.OnlyInB, sb.Label)
		}
	}
	if len(res.SharedSensors) == 0 {
		res.Compatible = false
		res.Warnings = append(res.Warnings, "No shared sensors between these two reports.")
	}

	// Compare categorized findings between A and B.
	findingKey := func(f finding) string {
		sensor := ""
		if f.Explore != nil && len(f.Explore.Sensors) > 0 {
			sensor = strings.Join(f.Explore.Sensors, "+")
		}
		return f.Category + "|" + sensor
	}
	byKeyA := map[string]finding{}
	for _, f := range a.Findings {
		if f.Category != "" {
			byKeyA[findingKey(f)] = f
		}
	}
	matchedA := map[string]bool{}
	for _, fb := range b.Findings {
		if fb.Category == "" {
			continue
		}
		k := findingKey(fb)
		sensor := ""
		if fb.Explore != nil && len(fb.Explore.Sensors) > 0 {
			sensor = strings.Join(fb.Explore.Sensors, ", ")
		}
		if fa, ok := byKeyA[k]; ok {
			matchedA[k] = true
			res.FindingDiffs = append(res.FindingDiffs, findingDiffItem{
				Category: fb.Category, Sensor: sensor, Status: "persistent", TitleA: fa.Title, TitleB: fb.Title,
			})
		} else {
			res.FindingDiffs = append(res.FindingDiffs, findingDiffItem{
				Category: fb.Category, Sensor: sensor, Status: "new_in_b", TitleB: fb.Title,
			})
		}
	}
	for k, fa := range byKeyA {
		if matchedA[k] {
			continue
		}
		sensor := ""
		if fa.Explore != nil && len(fa.Explore.Sensors) > 0 {
			sensor = strings.Join(fa.Explore.Sensors, ", ")
		}
		res.FindingDiffs = append(res.FindingDiffs, findingDiffItem{
			Category: fa.Category, Sensor: sensor, Status: "resolved_from_a", TitleA: fa.Title,
		})
	}
	return res
}

func (s *store) reportsToCompare(ctx context.Context, idA, idB string) (savedReportDetail, savedReportDetail, error) {
	if idA == "" || idB == "" || idA == idB {
		return savedReportDetail{}, savedReportDetail{}, problem{400, "Choose two distinct saved reports to compare"}
	}
	repA, err := s.getVisibleReport(ctx, idA)
	if err != nil {
		return savedReportDetail{}, savedReportDetail{}, err
	}
	repB, err := s.getVisibleReport(ctx, idB)
	if err != nil {
		return savedReportDetail{}, savedReportDetail{}, err
	}
	if repA.Scope.Gateway == "" || repA.Scope.Gateway != repB.Scope.Gateway {
		return savedReportDetail{}, savedReportDetail{}, problem{400, "Choose reports from the same site"}
	}
	return repA, repB, nil
}

func (a *app) compareReportsHandler(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	repA, repB, err := a.reportsToCompare(r.Context(), q.Get("a"), q.Get("b"))
	if err != nil {
		return err
	}
	return respond(w, buildReportComparison(repA, repB))
}

// compareAnalyzeHandler submits an explicit user-confirmed AI comparison of two saved reports.
func (a *app) compareAnalyzeHandler(w http.ResponseWriter, r *http.Request) error {
	if a.apiKey == "" {
		return problem{503, "OpenAI API key is missing"}
	}
	var body struct {
		A string `json:"a"`
		B string `json:"b"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	repA, repB, err := a.reportsToCompare(r.Context(), body.A, body.B)
	if err != nil {
		return err
	}
	select {
	case a.analysisLock <- struct{}{}:
		defer func() { <-a.analysisLock }()
	default:
		return problem{429, "Analysis in progress"}
	}
	cfg, err := a.Settings(r.Context())
	if err != nil {
		return err
	}
	comp := buildReportComparison(repA, repB)
	summaryPayload, err := json.Marshal(map[string]any{
		"reportA": map[string]any{
			"createdAt": repA.CreatedAt, "focusStart": repA.Scope.Start, "focusEnd": repA.Scope.End,
			"objective": repA.Scope.Objective, "analysis": repA.Analysis, "quality": repA.Quality,
			"findings": repA.Findings,
		},
		"reportB": map[string]any{
			"createdAt": repB.CreatedAt, "focusStart": repB.Scope.Start, "focusEnd": repB.Scope.End,
			"objective": repB.Scope.Objective, "analysis": repB.Analysis, "quality": repB.Quality,
			"findings": repB.Findings,
		},
		"localDiff": map[string]any{
			"warnings": comp.Warnings, "sharedSensors": comp.SharedSensors, "findingDiffs": comp.FindingDiffs,
		},
	})
	if err != nil {
		return err
	}
	raw, err := a.ask(r.Context(), cfg, "Compare Report A (earlier/reference) with Report B (later/target). Summarize what meaningfully improved, worsened, or persisted using only the provided validated report summaries and localDiff.\n"+string(summaryPayload), "custom", "overview")
	if err != nil {
		return err
	}
	// Either report can be removed or hidden during the external request.
	var visible int
	if err := a.QueryRowContext(r.Context(), `SELECT count(*) FROM analysis_reports r
 WHERE r.id IN (?, ?) AND r.gateway = ? AND `+visibleReportFilterSQL, body.A, body.B, repA.Scope.Gateway).Scan(&visible); err != nil {
		return err
	}
	if visible != 2 {
		return problem{409, "A report in this comparison is no longer available"}
	}
	// Resolve findings without allowing fabricated evidence_ids.
	out := interpretation{Analysis: raw.Analysis, Quality: raw.Quality, Findings: make([]finding, 0, len(raw.Findings))}
	for _, rf := range raw.Findings {
		out.Findings = append(out.Findings, finding{
			Title: rf.Title, Category: rf.Category, Direction: rf.Direction,
			Importance: rf.Importance, Confidence: rf.Confidence,
			Evidence: rf.Evidence, Explanation: rf.Explanation, Recommendation: rf.Recommendation,
		})
	}
	return respond(w, out)
}

// ---- Phase 3.20: Recurring Findings Detection ----

// annotateRecurrence matches each finding in the new report against recent visible saved reports
// using calculated evidence and stable (category, sensor, metric) classifications — never prose similarity.
func (s *store) annotateRecurrence(ctx context.Context, current *insight, curSnap reportSnapshot) {
	query := `SELECT r.id, r.created_at, r.report_json, r.evidence_json
 FROM analysis_reports r WHERE ` + visibleReportFilterSQL
	var args []any
	if current.Scope.Gateway != "" {
		query += ` AND r.gateway = ?`
		args = append(args, current.Scope.Gateway)
	}
	query += ` ORDER BY r.created_at DESC LIMIT 8`
	rows, err := s.QueryContext(ctx, query, args...)
	if err != nil {
		return
	}
	defer rows.Close()

	type priorEntry struct {
		id        string
		createdAt int64
		rep       insight
		snap      reportSnapshot
	}
	var priors []priorEntry
	for rows.Next() {
		var p priorEntry
		var repJSON, evJSON string
		if err := rows.Scan(&p.id, &p.createdAt, &repJSON, &evJSON); err != nil {
			continue
		}
		if json.Unmarshal([]byte(repJSON), &p.rep) != nil {
			continue
		}
		_ = json.Unmarshal([]byte(evJSON), &p.snap)
		priors = append(priors, p)
	}
	if len(priors) == 0 {
		for i := range current.Findings {
			if current.Findings[i].Category != "" {
				current.Findings[i].Recurrence = &findingRecurrence{Status: "new"}
			}
		}
		return
	}

	curSnapByMAC := map[string]sensorSnapshot{}
	for _, sn := range curSnap.Sensors {
		curSnapByMAC[sn.Mac] = sn
	}

	findingSensors := func(f finding) []string {
		if f.Explore != nil && len(f.Explore.Sensors) > 0 {
			return f.Explore.Sensors
		}
		if f.Visualization != nil && len(f.Visualization.Sensors) > 0 {
			return f.Visualization.Sensors
		}
		return nil
	}
	findingMetric := func(f finding) string {
		if f.Explore != nil && f.Explore.Metric != "" {
			return f.Explore.Metric
		}
		if f.Visualization != nil && f.Visualization.Metric != "" {
			return f.Visualization.Metric
		}
		return ""
	}
	sameCluster := func(a, b finding) bool {
		if a.Category == "" || a.Category != b.Category {
			return false
		}
		ma, mb := findingMetric(a), findingMetric(b)
		if ma != "" && mb != "" && ma != mb {
			return false
		}
		sa, sb := findingSensors(a), findingSensors(b)
		if len(sa) == 0 || len(sb) == 0 {
			return true
		}
		for _, x := range sa {
			for _, y := range sb {
				if x == y {
					return true
				}
			}
		}
		return false
	}

	// Track which findings from the most recent prior report are still observed.
	latestPrior := priors[0]
	matchedPriorIdx := map[int]bool{}

	for i := range current.Findings {
		f := &current.Findings[i]
		if f.Category == "" {
			continue
		}
		streak := 0
		var history []string
		var firstPriorID string
		var firstPriorDate int64
		var matchedPriorSnap *reportSnapshot

		for pIdx, p := range priors {
			foundInThis := false
			for j, pf := range p.rep.Findings {
				if sameCluster(*f, pf) {
					foundInThis = true
					if pIdx == 0 {
						matchedPriorIdx[j] = true
						cp := p.snap
						matchedPriorSnap = &cp
					}
					break
				}
			}
			if foundInThis {
				streak++
				history = append(history, p.id)
				if firstPriorID == "" {
					firstPriorID = p.id
					firstPriorDate = p.createdAt
				}
			} else {
				break // consecutive streak ended
			}
		}

		if streak == 0 {
			f.Recurrence = &findingRecurrence{Status: "new"}
			continue
		}

		status := "recurring"
		note := fmt.Sprintf("Observed in %d consecutive reports", streak+1)
		// Check whether calculated magnitude improved compared with the immediately prior report.
		if matchedPriorSnap != nil {
			if improvedNote := checkMetricImprovement(*f, curSnapByMAC, *matchedPriorSnap); improvedNote != "" {
				status = "improving"
				note = improvedNote
			}
		}
		f.Recurrence = &findingRecurrence{
			Status:        status,
			Streak:        streak + 1,
			PriorReportID: firstPriorID,
			PriorDate:     firstPriorDate,
			Note:          note,
			History:       history,
		}
	}

	// Evaluate findings from the latest prior report that were NOT present in the current report.
	for j, pf := range latestPrior.rep.Findings {
		if matchedPriorIdx[j] || pf.Category == "" || pf.Importance == "positive" {
			continue
		}
		macs := findingSensors(pf)
		metric := findingMetric(pf)
		// Only mark as no_longer_observed when current report has sufficient comparable coverage (>=60%).
		comparable := len(macs) > 0
		for _, mac := range macs {
			sn, ok := curSnapByMAC[mac]
			if !ok || sn.FocusCoverage < 60.0 {
				comparable = false
				break
			}
		}
		status := "no_longer_observed"
		note := "Not observed in this report with comparable sensor coverage."
		if !comparable {
			status = "insufficient_evidence"
			note = "Not enough overlapping coverage in this report to confirm whether this issue resolved."
		}
		current.ResolvedFindings = append(current.ResolvedFindings, resolvedFinding{
			Title:         pf.Title,
			Category:      pf.Category,
			Sensors:       macs,
			Metric:        metric,
			Status:        status,
			PriorReportID: latestPrior.id,
			PriorDate:     latestPrior.createdAt,
			Note:          note,
		})
	}
}

func checkMetricImprovement(f finding, curByMAC map[string]sensorSnapshot, priorSnap reportSnapshot) string {
	priorByMAC := map[string]sensorSnapshot{}
	for _, s := range priorSnap.Sensors {
		priorByMAC[s.Mac] = s
	}
	if f.Explore == nil || len(f.Explore.Sensors) == 0 {
		return ""
	}
	mac := f.Explore.Sensors[0]
	cur, ok1 := curByMAC[mac]
	pri, ok2 := priorByMAC[mac]
	if !ok1 || !ok2 {
		return ""
	}
	switch f.Category {
	case "threshold_excursion":
		if cur.HumidityRange != nil && pri.HumidityRange != nil && cur.HumidityRange.PctOutsideCovered+3 < pri.HumidityRange.PctOutsideCovered {
			return fmt.Sprintf("Time outside humidity range fell from %.1f%% to %.1f%%", pri.HumidityRange.PctOutsideCovered, cur.HumidityRange.PctOutsideCovered)
		}
		if cur.TempRange != nil && pri.TempRange != nil && cur.TempRange.PctOutsideCovered+3 < pri.TempRange.PctOutsideCovered {
			return fmt.Sprintf("Time outside temperature range fell from %.1f%% to %.1f%%", pri.TempRange.PctOutsideCovered, cur.TempRange.PctOutsideCovered)
		}
	case "overnight_cooling":
		if cur.OvernightMean != nil && pri.OvernightMean != nil && math.Abs(*cur.OvernightMean)+0.4 < math.Abs(*pri.OvernightMean) {
			return fmt.Sprintf("Average overnight change narrowed from %+.1f °C to %+.1f °C", *pri.OvernightMean, *cur.OvernightMean)
		}
	case "sensor_availability":
		if cur.FocusCoverage > pri.FocusCoverage+10 {
			return fmt.Sprintf("Focus coverage improved from %.1f%% to %.1f%%", pri.FocusCoverage, cur.FocusCoverage)
		}
	}
	return ""
}
