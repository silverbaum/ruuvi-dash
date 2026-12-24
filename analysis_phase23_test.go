// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func nullF(v float64) sql.NullFloat64 { return sql.NullFloat64{Float64: v, Valid: true} }

func postTag(t *testing.T, a *app, mac string, at int64, temp, hum, pres float64, ax, ay, az *float64) {
	t.Helper()
	tagObj := map[string]any{
		"id":          mac,
		"timestamp":   at,
		"temperature": temp,
		"humidity":    hum,
		"pressure":    pres * 1000, // Pa -> kPa
	}
	if ax != nil {
		tagObj["accelX"] = *ax
	}
	if ay != nil {
		tagObj["accelY"] = *ay
	}
	if az != nil {
		tagObj["accelZ"] = *az
	}
	payload, err := json.Marshal(map[string]any{
		"data": map[string]any{
			"gw_mac": "GW",
			"tags":   map[string]any{mac: tagObj},
		},
	})
	check(t, err)
	post(t, a, string(payload), 200)
}

func TestSensorMetadataValidationPersistenceAndPrivacy(t *testing.T) {
	a := isolated(t)
	now := time.Now().Unix()
	postTag(t, a, "BED", now-10, 20.5, 50, 101.3, nil, nil, nil)
	postTag(t, a, "HID", now-10, 18.0, 45, 101.3, nil, nil, nil)
	c, csrf := signIn(t, a)

	res := call(t, a, "GET", "/api/admin", "", 200, c, "")
	var adminData struct {
		Settings settings `json:"settings"`
	}
	check(t, json.Unmarshal(res.Body.Bytes(), &adminData))
	cfg := adminData.Settings

	// Configure metadata including zero as a valid bound and independent single bound.
	cfg.Sensors[0].Name = "Bedroom"
	cfg.Sensors[0].LocationType = optField[string]{Set: true, Valid: true, Value: "bedroom"}
	cfg.Sensors[0].Description = optField[string]{Set: true, Valid: true, Value: "North-facing window; radiator heating."}
	cfg.Sensors[0].TempMin = optField[float64]{Set: true, Valid: true, Value: 0}
	cfg.Sensors[0].TempMax = optField[float64]{Set: true, Valid: true, Value: 23.5}
	cfg.Sensors[0].HumidityMax = optField[float64]{Set: true, Valid: true, Value: 60}
	cfg.Sensors[0].MovementExpected = optField[bool]{Set: true, Valid: true, Value: false}

	cfg.Sensors[1].Name = "SecretRoom"
	cfg.Sensors[1].Hidden = true
	cfg.Sensors[1].Description = optField[string]{Set: true, Valid: true, Value: "TOP_SECRET_CONTEXT"}

	raw, err := json.Marshal(cfg)
	check(t, err)
	call(t, a, "POST", "/api/admin/settings", string(raw), 200, c, csrf)

	// Public /api/overview must NEVER expose private sensor metadata.
	ov := call(t, a, "GET", "/api/overview", "", 200, nil, "")
	if strings.Contains(ov.Body.String(), "North-facing") || strings.Contains(ov.Body.String(), "temp_min") || strings.Contains(ov.Body.String(), "TOP_SECRET_CONTEXT") {
		t.Fatalf("leaked private metadata on public overview: %s", ov.Body.String())
	}

	// Older client omitting metadata fields must preserve existing metadata.
	legacyPayload := map[string]any{
		"gateways":                cfg.Gateways,
		"retention":               cfg.Retention,
		"record_interval_seconds": cfg.RecordIntervalSeconds,
		"record_on_change":        cfg.RecordOnChange,
		"max_interval_seconds":    cfg.MaxIntervalSeconds,
		"temperature_change":      cfg.TemperatureChange,
		"humidity_change":         cfg.HumidityChange,
		"pressure_change":         cfg.PressureChange,
		"acceleration_change":     cfg.AccelerationChange,
		"stale":                   cfg.Stale,
		"inactive_hours":          cfg.InactiveHours,
		"archive_days":            cfg.ArchiveDays,
		"site":                    cfg.Site,
		"model":                   cfg.Model,
		"effort":                  cfg.Effort,
		"sensors": []map[string]any{
			{"mac": "HID", "name": "SecretRoom", "position": 0, "hidden": true, "pinned": false},
			{"mac": "BED", "name": "Master Bedroom", "position": 1, "hidden": false, "pinned": true},
		},
	}
	rawLegacy, err := json.Marshal(legacyPayload)
	check(t, err)
	call(t, a, "POST", "/api/admin/settings", string(rawLegacy), 200, c, csrf)

	// Verify metadata survived both legacy client omission AND sensor reordering.
	sBed, err := a.GetSensor(t.Context(), "BED")
	check(t, err)
	if sBed.Name != "Master Bedroom" || sBed.LocationType != "bedroom" || !strings.Contains(sBed.Description, "North-facing") ||
		!sBed.TempMin.Valid || sBed.TempMin.Float64 != 0 || !sBed.TempMax.Valid || sBed.TempMax.Float64 != 23.5 ||
		sBed.HumidityMin.Valid || !sBed.HumidityMax.Valid || sBed.HumidityMax.Float64 != 60 ||
		!sBed.MovementExpected.Valid || sBed.MovementExpected.Bool {
		t.Fatalf("metadata not preserved: %+v", sBed)
	}

	// Validation checks: inverted temp, humidity > 100, humidity < 0, long description, long location_type.
	badCases := []func(c *settings){
		func(s *settings) {
			s.Sensors[0].TempMin = optField[float64]{Set: true, Valid: true, Value: 25}
			s.Sensors[0].TempMax = optField[float64]{Set: true, Valid: true, Value: 20}
		},
		func(s *settings) {
			s.Sensors[0].HumidityMin = optField[float64]{Set: true, Valid: true, Value: -1}
		},
		func(s *settings) {
			s.Sensors[0].HumidityMax = optField[float64]{Set: true, Valid: true, Value: 101}
		},
		func(s *settings) {
			s.Sensors[0].HumidityMin = optField[float64]{Set: true, Valid: true, Value: 70}
			s.Sensors[0].HumidityMax = optField[float64]{Set: true, Valid: true, Value: 50}
		},
		func(s *settings) {
			s.Sensors[0].Description = optField[string]{Set: true, Valid: true, Value: strings.Repeat("a", 501)}
		},
		func(s *settings) {
			s.Sensors[0].LocationType = optField[string]{Set: true, Valid: true, Value: strings.Repeat("x", 65)}
		},
	}
	for idx, mutate := range badCases {
		res = call(t, a, "GET", "/api/admin", "", 200, c, "")
		check(t, json.Unmarshal(res.Body.Bytes(), &adminData))
		mutate(&adminData.Settings)
		rawBad, _ := json.Marshal(adminData.Settings)
		call(t, a, "POST", "/api/admin/settings", string(rawBad), 400, c, csrf)
		// Ensure previous valid state was untouched (atomic rollback).
		cur, err := a.GetSensor(t.Context(), "BED")
		check(t, err)
		if cur.TempMax.Float64 != 23.5 {
			t.Fatalf("case %d mutated state on failed validation", idx)
		}
	}

	// Clear expected bounds explicitly.
	res = call(t, a, "GET", "/api/admin", "", 200, c, "")
	check(t, json.Unmarshal(res.Body.Bytes(), &adminData))
	for i := range adminData.Settings.Sensors {
		if adminData.Settings.Sensors[i].Mac == "BED" {
			adminData.Settings.Sensors[i].TempMin = optField[float64]{Set: true, Valid: false}
			adminData.Settings.Sensors[i].TempMax = optField[float64]{Set: true, Valid: false}
			adminData.Settings.Sensors[i].MovementExpected = optField[bool]{Set: true, Valid: false}
		}
	}
	rawClear, _ := json.Marshal(adminData.Settings)
	call(t, a, "POST", "/api/admin/settings", string(rawClear), 200, c, csrf)

	// Verify metadata survives SQLite backup and restart.
	snap := call(t, a, "GET", "/api/admin/backup", "", 200, c, "")
	bPath := filepath.Join(t.TempDir(), "backup.db")
	check(t, os.WriteFile(bPath, snap.Body.Bytes(), 0600))
	b := boot(t, bPath, a.password)
	defer b.Close()
	restored, err := b.GetSensor(t.Context(), "BED")
	check(t, err)
	if restored.LocationType != "bedroom" || restored.TempMin.Valid || restored.TempMax.Valid || restored.MovementExpected.Valid || !restored.HumidityMax.Valid || restored.HumidityMax.Float64 != 60 {
		t.Fatalf("unexpected restored metadata: %+v", restored)
	}
}

func TestDailyOvernightRangesCrossSensorAndEvents(t *testing.T) {
	a := isolated(t)
	zone, err := time.LoadLocation("Europe/Helsinki")
	check(t, err)

	// Span 3 days crossing the Oct 25 2026 DST fall-back (25h local day).
	base := time.Date(2026, 10, 23, 0, 0, 0, 0, zone).Unix()
	end := time.Date(2026, 10, 26, 12, 0, 0, 0, zone).Unix()

	// Seed BED (bedroom: cools 2.0 C overnight, humidity goes above 60% briefly) and OUT (outdoor).
	for ts := base; ts <= end; ts += 600 {
		lt := time.Unix(ts, 0).In(zone)
		h := float64(lt.Hour()) + float64(lt.Minute())/60.0
		bedTemp := 22.0
		if h >= 22 {
			bedTemp = 22.0 - (h-22)*0.25
		} else if h < 6 {
			bedTemp = 21.5 - h*0.25
		}
		bedHum := 50.0
		if h >= 2 && h < 4 {
			bedHum = 65.0 // above configured 60% limit
		}
		outTemp := 8.0 + 3.0*math.Sin((h-10)*math.Pi/12)
		postTag(t, a, "BED", ts, bedTemp, bedHum, 101.2, nil, nil, nil)
		postTag(t, a, "OUT", ts, outTemp, 78.0, 101.2, nil, nil, nil)
	}
	// Configure metadata & expected ranges.
	_, err = a.Exec(`UPDATE sensors SET name='Bedroom', location_type='bedroom', temp_min=18, temp_max=23, humidity_max=60 WHERE mac='BED'`)
	check(t, err)
	_, err = a.Exec(`UPDATE sensors SET name='Balcony', location_type='outdoor' WHERE mac='OUT'`)
	check(t, err)

	cfg, err := a.Settings(t.Context())
	check(t, err)
	scope, err := buildCustomScope(base, end, nil, nil, "none", 0, 0, "Europe/Helsinki", "heating", "", end)
	check(t, err)
	rep, err := a.buildAnalysisReport(t.Context(), scope, cfg)
	check(t, err)

	for _, want := range []string{
		"sensor_context,s1,Bedroom [BED],bedroom",
		"sensor_context,s2,Balcony [OUT],outdoor",
		"overnight_summary,s1,",
		"expected_range,s1,",
		"cross_sensor,",
		"daily,s1,e",
		"overnight,s1,e",
	} {
		if !strings.Contains(rep.input, want) {
			t.Fatalf("missing %q in report:\n%s", want, rep.input)
		}
	}
	printed := map[string]bool{}
	for _, id := range regexp.MustCompile(`\be\d+\b`).FindAllString(rep.input, -1) {
		printed[id] = true
		if _, ok := rep.evidence.byID[id]; !ok {
			t.Fatalf("report prints unregistered evidence %s", id)
		}
	}
	for _, ev := range rep.evidence.items {
		if !printed[ev.ID] {
			t.Fatalf("evidence %s (%s) is registered but never shown to the model", ev.ID, ev.Kind)
		}
	}
	// Verify DST day 2026-10-25 had 25h covered (90000s, not 86400s).
	obsRows, err := a.QueryContext(t.Context(), `SELECT measured,temperature,humidity,pressure FROM readings WHERE mac='BED' ORDER BY measured`)
	check(t, err)
	var obs []observation
	for obsRows.Next() {
		var o observation
		check(t, obsRows.Scan(&o.Time, &o.Temperature, &o.Humidity, &o.Pressure))
		obs = append(obs, o)
	}
	obsRows.Close()
	segs := buildSegments(obs, base, end, end, 600)
	days, nights := computeDailyAndOvernight(segs, base, end, rep.sensorByMAC["BED"], zone)
	var foundDST bool
	for _, d := range days {
		if d.Date == "2026-10-25" {
			foundDST = true
			if d.CoveredSeconds != 25*3600 {
				t.Fatalf("expected 25h (90000s) on DST fall-back day, got %d", d.CoveredSeconds)
			}
		}
	}
	if !foundDST {
		t.Fatal("missing DST day 2026-10-25")
	}
	if nights.Qualifying < 2 || nights.MeanChange == nil || *nights.MeanChange >= -1.0 {
		t.Fatalf("expected qualifying overnight cooling, got %+v", nights)
	}
}

func TestEventRecoveryAndUncappedTotals(t *testing.T) {
	// Test recovery calculation: drop by 3C, recover within 10% (0.3C) sustained for 5 min.
	var readings []observation
	// Pre-event stable 22C
	for ts := int64(0); ts <= 300; ts += 60 {
		readings = append(readings, observation{point: point{Time: ts, Temperature: 22, Humidity: 45, Pressure: 101}})
	}
	// Sudden drop to 19C at t=360
	readings = append(readings, observation{point: point{Time: 360, Temperature: 19, Humidity: 45, Pressure: 101}})
	readings = append(readings, observation{point: point{Time: 420, Temperature: 20, Humidity: 45, Pressure: 101}})
	// Back within 10% (>= 21.7C) from t=600 through t=960 (6 minutes > 5 min)
	for ts := int64(600); ts <= 960; ts += 60 {
		readings = append(readings, observation{point: point{Time: ts, Temperature: 21.8, Humidity: 45, Pressure: 101}})
	}
	evs := detectSensorEvents(readings, 0, 1000, 1000, 600, 0)
	if len(evs) != 1 || evs[0].Kind != "cooling" {
		t.Fatalf("expected 1 cooling event, got %+v", evs)
	}
	if evs[0].RecoveryMinutes == nil || math.Abs(*evs[0].RecoveryMinutes-4.0) > 0.1 {
		t.Fatalf("expected ~4.0 min recovery, got %v", evs[0].RecoveryMinutes)
	}

	// Uncapped totals beyond Explore's 200-event limit.
	var many []observation
	for i := int64(0); i < 500; i++ {
		z := 1.0
		if i%2 == 1 {
			z = -1.0
		}
		many = append(many, observation{
			point: point{Time: i * 350, Temperature: 20, Humidity: 50, Pressure: 101},
			x:     nullF(0), y: nullF(0), z: nullF(z),
		})
	}
	allEvs := detectSensorEvents(many, 0, 500*350, 500*350, 600, 0)
	if len(allEvs) <= eventLimit {
		t.Fatalf("expected > %d events without cap, got %d", eventLimit, len(allEvs))
	}
}

func TestPhase3InteractiveSavedReportsPrivacyAndRecurrence(t *testing.T) {
	a := isolated(t)
	a.apiKey = "test"
	now := time.Now().Unix()

	// Seed 2 visible sensors across 2 days + 1 reading AFTER cutoff to verify historical cutoff.
	for ts := now - 2*86400; ts <= now-3600; ts += 600 {
		postTag(t, a, "S1", ts, 21.0, 52.0, 101.2, nil, nil, nil)
		postTag(t, a, "S2", ts, 19.0, 58.0, 101.2, nil, nil, nil)
	}
	// Reading after the custom window end (must be excluded from custom range ending at now-3600).
	postTag(t, a, "S1", now-60, 42.0, 95.0, 99.0, nil, nil, nil)
	_, err := a.Exec(`UPDATE sensors SET name='Bedroom', location_type='bedroom', humidity_max=60 WHERE mac='S1'`)
	check(t, err)
	_, err = a.Exec(`UPDATE sensors SET name='Living', location_type='living_room' WHERE mac='S2'`)
	check(t, err)

	c, csrf := signIn(t, a)
	requests := 0

	// Preview makes ZERO OpenAI requests and returns sensor metadata + coverage.
	a.client.Transport = stub(func(req *http.Request) (*http.Response, error) {
		requests++
		var body struct{ Input, Instructions string }
		check(t, json.NewDecoder(req.Body).Decode(&body))
		// Verify readings after custom end (42.0 C) were excluded when custom range was sent.
		if strings.Contains(body.Input, "42.000") && strings.Contains(body.Instructions, "Selected historical interval") {
			t.Fatal("leaked post-cutoff reading into historical custom analysis")
		}
		reply := `{
			"analysis": "Bedroom humidity stayed near expected limits while living room was cooler.",
			"quality": "Good coverage across both sensors.",
			"findings": [
				{
					"title": "Cooler living room",
					"category": "cross_sensor_difference",
					"direction": "shift",
					"importance": "noteworthy",
					"confidence": "high",
					"evidence": "Bedroom averaged 2.0 C warmer than Living.",
					"explanation": "Room heating may differ.",
					"recommendation": "Compare radiator settings.",
					"evidence_ids": ["e1"],
					"visualization": {
						"type": "difference",
						"metric": "temperature",
						"secondary_metric": null,
						"sensors": ["s1", "s2"],
						"evidence_ids": ["e1"],
						"title": "Bedroom minus Living",
						"highlight": "divergence"
					}
				},
				{
					"title": "Hallucinated finding",
					"category": "temperature_anomaly",
					"direction": "spike",
					"importance": "unusual",
					"confidence": "low",
					"evidence": "Invented sensor spike.",
					"explanation": null,
					"recommendation": null,
					"evidence_ids": ["e9999"],
					"visualization": null
				},
				{
					"title": "Uncited finding",
					"category": "temperature_anomaly",
					"direction": "shift",
					"importance": "noteworthy",
					"confidence": "medium",
					"evidence": "Claim without calculated evidence.",
					"explanation": null,
					"recommendation": null,
					"evidence_ids": [],
					"visualization": null
				},
				{
					"title": "Partly invented citations",
					"category": "temperature_anomaly",
					"direction": "shift",
					"importance": "noteworthy",
					"confidence": "medium",
					"evidence": "Mixes a real and an invented evidence row.",
					"explanation": null,
					"recommendation": null,
					"evidence_ids": ["e1", "e9999"],
					"visualization": null
				}
			]
		}`
		return analysisResponse(t, "completed", reply), nil
	})

	// 1. Validate objective / question / range rejections before contacting OpenAI.
	call(t, a, "POST", "/analyze", `{"objective":"custom","question":""}`, 400, c, csrf)
	call(t, a, "POST", "/analyze", `{"objective":"bad_obj"}`, 400, c, csrf)
	call(t, a, "POST", "/analyze", fmt.Sprintf(`{"start":%d,"end":%d}`, now-100, now-200), 400, c, csrf)
	call(t, a, "POST", "/analyze", fmt.Sprintf(`{"start":%d,"end":%d}`, now-100, now+3600), 400, c, csrf)
	call(t, a, "POST", "/analyze", `{"sensors":["UNKNOWN"]}`, 400, c, csrf)
	call(t, a, "POST", "/analyze", `{"sensors":["S1","S1"]}`, 400, c, csrf)
	if requests != 0 {
		t.Fatalf("invalid scopes contacted OpenAI (%d times)", requests)
	}

	// 2. Scope preview triggers zero OpenAI calls.
	prevBody := fmt.Sprintf(`{"start":%d,"end":%d,"sensors":["S1","S2"],"objective":"heating","compareMode":"previous","timezone":"Europe/Helsinki"}`, now-86400-3600, now-3600)
	prevRes := call(t, a, "POST", "/api/analyze/preview", prevBody, 200, c, csrf)
	if requests != 0 || !strings.Contains(prevRes.Body.String(), `"willSave":true`) {
		t.Fatalf("preview error: reqs=%d body=%s", requests, prevRes.Body.String())
	}

	// 3. Submit with requestId -> saved automatically, uncited or partly invented findings stripped, valid visualization resolved to real MACs!
	reqBody := fmt.Sprintf(`{"start":%d,"end":%d,"sensors":["S1","S2"],"objective":"heating","compareMode":"previous","timezone":"Europe/Helsinki","requestId":"req-dedup-1"}`, now-86400-3600, now-3600)
	res1 := call(t, a, "POST", "/analyze", reqBody, 200, c, csrf)
	var ins1 insight
	check(t, json.Unmarshal(res1.Body.Bytes(), &ins1))
	if !ins1.Saved || ins1.ID == "" || len(ins1.Findings) != 1 || ins1.Findings[0].Title != "Cooler living room" {
		t.Fatalf("unexpected report 1: %+v", ins1)
	}
	if ins1.Findings[0].Explore == nil || len(ins1.Findings[0].Explore.Sensors) == 0 || ins1.Findings[0].Visualization == nil || ins1.Findings[0].Visualization.Sensors[0] != "S1" {
		t.Fatalf("explore/viz not resolved: %+v", ins1.Findings[0])
	}
	if len(ins1.Evidence) != 1 || ins1.Evidence[0].ID != "e1" {
		t.Fatalf("response should carry only cited evidence, got %+v", ins1.Evidence)
	}
	if requests != 1 {
		t.Fatalf("expected 1 OpenAI call, got %d", requests)
	}

	// 4. Duplicate requestId recovers saved report with ZERO additional OpenAI calls!
	resDup := call(t, a, "POST", "/analyze", reqBody, 200, c, csrf)
	var insDup insight
	check(t, json.Unmarshal(resDup.Body.Bytes(), &insDup))
	if insDup.ID != ins1.ID || requests != 1 {
		t.Fatalf("duplicate request_id did not deduplicate: id=%s reqs=%d", insDup.ID, requests)
	}

	// 5. Second distinct report detects recurring finding (streak = 2)!
	reqBody2 := fmt.Sprintf(`{"start":%d,"end":%d,"sensors":["S1","S2"],"objective":"heating","compareMode":"previous","timezone":"Europe/Helsinki","requestId":"req-dedup-2"}`, now-86400-3600, now-3600)
	res2 := call(t, a, "POST", "/analyze", reqBody2, 200, c, csrf)
	var ins2 insight
	check(t, json.Unmarshal(res2.Body.Bytes(), &ins2))
	if ins2.Findings[0].Recurrence == nil || ins2.Findings[0].Recurrence.Status != "recurring" || ins2.Findings[0].Recurrence.Streak != 2 {
		t.Fatalf("expected recurring streak=2, got %+v", ins2.Findings[0].Recurrence)
	}

	// 6. Test ALL 12 visualization types locally (0 OpenAI calls!).
	allTypes := []string{
		"timeseries", "baseline_band", "daily_heatmap", "difference",
		"scatter", "correlation_matrix", "time_lag", "event_timeline",
		"range_distribution", "overnight_cooling", "coverage", "period_comparison",
	}
	for _, vt := range allTypes {
		vReq := fmt.Sprintf(`{"type":%q,"metric":"temperature","secondaryMetric":"humidity","sensors":["S1","S2"],"start":%d,"end":%d,"timezone":"Europe/Helsinki","reportId":%q}`,
			vt, now-86400-3600, now-3600, ins1.ID)
		vRes := call(t, a, "POST", "/api/analyze/visualization", vReq, 200, c, csrf)
		if !strings.Contains(vRes.Body.String(), `"type":"`+vt+`"`) {
			t.Fatalf("viz %s failed: %s", vt, vRes.Body.String())
		}
	}
	vizBody := func(body string) string {
		return call(t, a, "POST", "/api/analyze/visualization", body, 200, c, csrf).Body.String()
	}
	diff := vizBody(fmt.Sprintf(`{"type":"difference","metric":"temperature","sensors":["S2","S1"],"start":%d,"end":%d,"timezone":"Europe/Helsinki"}`, now-86400-3600, now-3600))
	if !strings.Contains(diff, `"labelA":"Living"`) || !strings.Contains(diff, `"labelB":"Bedroom"`) {
		t.Fatalf("difference ignored requested sensor order: %s", diff)
	}
	heat := vizBody(fmt.Sprintf(`{"type":"daily_heatmap","metric":"temperature","mode":"excursion","sensors":["S1"],"start":%d,"end":%d,"timezone":"Europe/Helsinki"}`, now-86400-3600, now-3600))
	if !strings.Contains(heat, `"mode":"value"`) {
		t.Fatalf("unknown heatmap mode was not normalized: %s", heat)
	}
	empty := vizBody(fmt.Sprintf(`{"type":"timeseries","metric":"temperature","sensors":["S1"],"start":%d,"end":%d,"timezone":"Europe/Helsinki"}`, now-5*86400, now-4*86400))
	if strings.Contains(empty, "null") || !strings.Contains(empty, `"points":[]`) {
		t.Fatalf("empty timeseries should serialize empty arrays: %s", empty)
	}
	// Unauthenticated request for range_distribution must be rejected (401).
	call(t, a, "POST", "/api/analyze/visualization", fmt.Sprintf(`{"type":"range_distribution","metric":"temperature","start":%d,"end":%d}`, now-86400, now), 401, nil, "")

	// 7. History list, filter, compare locally (0 extra OpenAI calls).
	listRes := call(t, a, "GET", "/api/analysis/reports?objective=heating&sensor=S1", "", 200, c, "")
	if !strings.Contains(listRes.Body.String(), ins1.ID) || !strings.Contains(listRes.Body.String(), ins2.ID) {
		t.Fatalf("history missing reports: %s", listRes.Body.String())
	}
	cmpRes := call(t, a, "GET", "/api/analysis/compare?a="+url.QueryEscape(ins1.ID)+"&b="+url.QueryEscape(ins2.ID), "", 200, c, "")
	if !strings.Contains(cmpRes.Body.String(), `"compatible":true`) || !strings.Contains(cmpRes.Body.String(), `"persistent"`) {
		t.Fatalf("unexpected comparison: %s", cmpRes.Body.String())
	}
	if requests != 2 {
		t.Fatalf("local history/compare/viz triggered OpenAI (%d)", requests)
	}

	// 8. Privacy: hiding sensor S2 immediately suppresses reports referencing S2!
	_, err = a.Exec(`UPDATE sensors SET hidden=1 WHERE mac='S2'`)
	check(t, err)
	call(t, a, "GET", "/api/analysis/reports/"+ins1.ID, "", 404, c, "")
	call(t, a, "GET", "/api/analysis/compare?a="+ins1.ID+"&b="+ins2.ID, "", 404, c, "")
	listHidden := call(t, a, "GET", "/api/analysis/reports", "", 200, c, "")
	if !strings.Contains(listHidden.Body.String(), `"total":0`) {
		t.Fatalf("hidden sensor report still listed: %s", listHidden.Body.String())
	}

	// 9. Forgetting a sensor permanently invalidates its historical reports even if re-registered!
	_, err = a.Exec(`UPDATE sensors SET hidden=0 WHERE mac='S2'`)
	check(t, err)
	_, err = a.Exec(`DELETE FROM readings WHERE mac='S2'`)
	check(t, err)
	call(t, a, "POST", "/api/admin/forget", `{"mac":"S2"}`, 200, c, csrf)
	// Re-register S2 via gateway upload.
	postTag(t, a, "S2", now, 20.0, 50.0, 101.0, nil, nil, nil)
	call(t, a, "GET", "/api/analysis/reports/"+ins1.ID, "", 404, c, "")

	// 10. Visibility change mid-flight (hidden while OpenAI runs) returns 409 and refuses to save/return.
	a.client.Transport = stub(func(req *http.Request) (*http.Response, error) {
		_, _ = a.Exec(`UPDATE sensors SET hidden=1 WHERE mac='S1'`)
		return analysisResponse(t, "completed", `{"analysis":"Secret","quality":"OK","findings":[]}`), nil
	})
	call(t, a, "POST", "/analyze?window=day", "", 409, c, csrf)
}

func TestPeriodComparisonPresetBaseline(t *testing.T) {
	a := isolated(t)
	end := time.Now().Unix() - 60
	c, csrf := signIn(t, a)

	// Preset baselines are the same hour on the previous three days for up to an
	// hour of focus, otherwise the preceding period of equal length.
	seed := func(mac string, from, to int64, temp float64) {
		for ts := from; ts <= to; ts += 300 {
			postTag(t, a, mac, ts, temp, 50, 101.2, nil, nil, nil)
		}
	}
	for day := int64(3); day > 0; day-- {
		seed("HOUR", end-day*86400-3600, end-day*86400, 18)
	}
	seed("HOUR", end-3600, end, 21)
	seed("DAY", end-2*86400, end-86400-300, 18)
	seed("DAY", end-86400, end, 21)

	for _, tc := range []struct {
		mac      string
		duration int64
	}{{"HOUR", 3600}, {"DAY", 86400}} {
		body := fmt.Sprintf(`{"type":"period_comparison","metric":"temperature","sensors":[%q],"start":%d,"end":%d,"compareMode":"preset"}`, tc.mac, end-tc.duration, end)
		res := call(t, a, "POST", "/api/analyze/visualization", body, 200, c, csrf)
		var chart struct {
			Data struct {
				Rows []struct {
					Mac                            string
					FocusMean, BaseMean, DeltaMean *float64
				}
			}
		}
		check(t, json.Unmarshal(res.Body.Bytes(), &chart))
		if len(chart.Data.Rows) != 1 {
			t.Fatalf("%s: expected one row, got %s", tc.mac, res.Body.String())
		}
		row := chart.Data.Rows[0]
		if row.Mac != tc.mac || row.FocusMean == nil || row.BaseMean == nil || row.DeltaMean == nil ||
			*row.FocusMean != 21 || *row.BaseMean != 18 || *row.DeltaMean != 3 {
			t.Fatalf("%s: unexpected comparison: %s", tc.mac, res.Body.String())
		}
	}
}
