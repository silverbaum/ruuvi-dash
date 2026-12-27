// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/silverbaum/ruuvi-dash/internal/db"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func makeHTTPResponse(code int, body string) *http.Response {
	return &http.Response{
		StatusCode: code,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func uploadMultipart(t *testing.T, a *app, path, filename string, data []byte, status int, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", filename)
	check(t, err)
	_, err = part.Write(data)
	check(t, err)
	check(t, mw.Close())

	req := httptest.NewRequest(http.MethodPost, "https://localhost"+path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if cookie != nil {
		req.AddCookie(cookie)
	}
	req.Header.Set("X-CSRF-Token", csrf)
	w := httptest.NewRecorder()
	a.routes().ServeHTTP(w, req)
	if w.Code != status {
		t.Fatalf("POST %s: got %d, want %d: %s", path, w.Code, status, w.Body.String())
	}
	return w
}

func TestProviderFixtureParsingAndValidation(t *testing.T) {
	elRaw, err := os.ReadFile("testdata/elering.json")
	check(t, err)
	elRows, err := parseEleringPrices(elRaw, "FI", 1797200000)
	check(t, err)
	if len(elRows) < 96 {
		t.Fatalf("expected >= 96 Elering rows, got %d", len(elRows))
	}
	if elRows[0].End-elRows[0].Start != 900 || elRows[0].Source != "elering" || elRows[0].Area != "FI" {
		t.Fatalf("unexpected Elering row: %+v", elRows[0])
	}

	// Hourly Elering fixture (60-minute resolution)
	hourlyJSON := `{"success":true,"data":{"fi":[{"timestamp":1735689600,"price":45.0},{"timestamp":1735693200,"price":-12.5}]}}`
	hRows, err := parseEleringPrices([]byte(hourlyJSON), "FI", 1735700000)
	check(t, err)
	if len(hRows) != 2 || hRows[0].End-hRows[0].Start != 3600 || hRows[1].EurMwh != -12.5 {
		t.Fatalf("unexpected hourly Elering rows: %+v", hRows)
	}

	// Out-of-bounds price rejected
	badPrice := `{"success":true,"data":{"fi":[{"timestamp":1735689600,"price":6000.0}]}}`
	if _, err := parseEleringPrices([]byte(badPrice), "FI", 1735700000); err == nil {
		t.Fatal("expected out-of-bounds price rejection")
	}
	// Non-quarter-aligned timestamp rejected
	badAlign := `{"success":true,"data":{"fi":[{"timestamp":1735689660,"price":50.0}]}}`
	if _, err := parseEleringPrices([]byte(badAlign), "FI", 1735700000); err == nil {
		t.Fatal("expected non-quarter timestamp rejection")
	}

	// porssisahko.net fixture (15-min, reverse order, .999Z endDate, VAT removal)
	psRaw, err := os.ReadFile("testdata/porssisahko.json")
	check(t, err)
	psRows, err := parsePorssisahkoPrices(psRaw, "FI", 1797200000)
	check(t, err)
	if len(psRows) != 192 {
		t.Fatalf("expected 192 porssisahko rows, got %d", len(psRows))
	}
	for i := 1; i < len(psRows); i++ {
		if psRows[i].Start <= psRows[i-1].Start {
			t.Fatalf("porssisahko rows not sorted ascending at %d", i)
		}
		if psRows[i].End-psRows[i].Start != 900 {
			t.Fatalf("porssisahko row not 900s: %+v", psRows[i])
		}
	}

	// VAT removal check: 24% before 1 Sep 2024, 25.5% from 1 Sep 2024, 0% on negative prices
	psVAT := `{"prices":[
		{"price":12.40,"startDate":"2024-08-31T20:00:00.000Z","endDate":"2024-08-31T20:59:59.999Z"},
		{"price":12.55,"startDate":"2024-08-31T21:00:00.000Z","endDate":"2024-08-31T21:59:59.999Z"},
		{"price":-5.00,"startDate":"2024-09-01T00:00:00.000Z","endDate":"2024-09-01T00:59:59.999Z"}
	]}`
	vRows, err := parsePorssisahkoPrices([]byte(psVAT), "FI", 1725200000)
	check(t, err)
	if math.Abs(vRows[0].EurMwh-100.0) > 1e-6 {
		t.Fatalf("expected 100 EUR/MWh (24%% VAT), got %f", vRows[0].EurMwh)
	}
	if math.Abs(vRows[1].EurMwh-100.0) > 1e-6 {
		t.Fatalf("expected 100 EUR/MWh (25.5%% VAT), got %f", vRows[1].EurMwh)
	}
	if math.Abs(vRows[2].EurMwh-(-50.0)) > 1e-6 {
		t.Fatalf("expected -50 EUR/MWh (0%% VAT on negative), got %f", vRows[2].EurMwh)
	}

	// FMI forecast fixture
	fmiRaw, err := os.ReadFile("testdata/fmi.xml")
	check(t, err)
	fcRows, err := parseFMIForecast(fmiRaw, 1797200000)
	check(t, err)
	if len(fcRows) < 24 {
		t.Fatalf("expected >= 24 FMI forecast points, got %d", len(fcRows))
	}
	if !fcRows[0].Wind.Valid || fcRows[0].Source != "fmi" {
		t.Fatalf("unexpected FMI row: %+v", fcRows[0])
	}

	// 1 MiB response body limit check
	a := isolated(t)
	a.energyClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return makeHTTPResponse(200, strings.Repeat("x", energyMaxBodyBytes+10)), nil
	})}
	if _, err := a.fetchPorssisahko(t.Context(), "FI"); err == nil || !strings.Contains(err.Error(), "1 MiB") {
		t.Fatalf("expected 1 MiB error, got %v", err)
	}
}

func TestTariffMathAndDST(t *testing.T) {
	cfg := db.EnergyConfig{
		VatPercent:     25.5,
		MarginC:        0.5,
		TransferDayC:   4.2,
		TransferNightC: sql.NullFloat64{Float64: 2.1, Valid: true},
		TaxC:           2.8275,
	}
	// Daytime positive price: 100 EUR/MWh -> 10 c/kWh * 1.255 = 12.55 c/kWh
	dayTS := time.Date(2026, 1, 15, 12, 0, 0, 0, helsinkiLoc).Unix()
	bd := computePriceBreakdown(dayTS, 100.0, cfg)
	if math.Abs(bd.SpotInclC-12.55) > 1e-6 || math.Abs(bd.TransferC-4.2) > 1e-6 {
		t.Fatalf("unexpected day breakdown: %+v", bd)
	}
	if math.Abs(bd.AllInC-(12.55+0.5+4.2+2.8275)) > 1e-6 {
		t.Fatalf("unexpected day all-in: %+v", bd)
	}
	// Nighttime negative price: -40 EUR/MWh -> -4.0 c/kWh (0% VAT!) + night transfer 2.1
	nightTS := time.Date(2026, 1, 15, 23, 0, 0, 0, helsinkiLoc).Unix()
	nbd := computePriceBreakdown(nightTS, -40.0, cfg)
	if math.Abs(nbd.SpotInclC-(-4.0)) > 1e-6 || math.Abs(nbd.TransferC-2.1) > 1e-6 {
		t.Fatalf("unexpected night negative breakdown: %+v", nbd)
	}
	// Single-rate transfer when TransferNightC is null
	cfg.TransferNightC = sql.NullFloat64{}
	if tr := transferRate(nightTS, cfg.TransferDayC, cfg.TransferNightC); tr != 4.2 {
		t.Fatalf("expected single rate 4.2, got %f", tr)
	}

	// Clock-change day durations in Europe/Helsinki
	s1, e1 := helsinkiDayBounds(time.Date(2026, 3, 29, 12, 0, 0, 0, helsinkiLoc))
	if (e1-s1)/900 != 92 {
		t.Fatalf("spring-forward day should have 92 quarters, got %d", (e1-s1)/900)
	}
	s2, e2 := helsinkiDayBounds(time.Date(2026, 10, 25, 12, 0, 0, 0, helsinkiLoc))
	if (e2-s2)/900 != 100 {
		t.Fatalf("fall-back day should have 100 quarters, got %d", (e2-s2)/900)
	}
}

func TestPollerRetryFallbackCommitBeforeNotifyAndPersistence(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "energy-persist.db")
	a := boot(t, dbPath, "admin-pass")
	elRaw, err := os.ReadFile("testdata/elering.json")
	check(t, err)
	psRaw, err := os.ReadFile("testdata/porssisahko.json")
	check(t, err)
	fmiRaw, err := os.ReadFile("testdata/fmi.xml")
	check(t, err)

	// Fake clock inside Helsinki release window (14:05 Helsinki on 2026-12-13)
	fakeNow := time.Date(2026, 12, 13, 14, 5, 0, 0, helsinkiLoc)
	a.nowFn = func() time.Time { return fakeNow }

	// Disabled energy must make zero requests.
	var requests atomic.Int32
	a.energyClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		return makeHTTPResponse(500, "secret-upstream-error"), nil
	})}
	a.pollEnergyOnce(t.Context())
	if requests.Load() != 0 {
		t.Fatalf("disabled energy should not poll, got %d requests", requests.Load())
	}

	// Enable energy + FMI forecast via admin API.
	c, csrf := signIn(t, a)
	cfgBody := `{"enabled":true,"public_visible":true,"area":"FI","price_source":"elering","forecast_source":"fmi","latitude":60.17,"longitude":24.94,"vat_percent":25.5,"margin_c":0.5,"transfer_day_c":4.0,"transfer_night_c":2.0,"tax_c":2.8,"comfort_floor":10,"frost_floor":5}`
	call(t, a, "POST", "/api/admin/energy", cfgBody, 200, c, csrf)

	// Seed model must have been created on enable.
	activeModel, err := a.ActiveEnergyModel(t.Context(), "")
	check(t, err)
	if activeModel.Kind != "seed" || math.Abs(activeModel.UaKwPerK-seedUAKWPerK) > 1e-9 {
		t.Fatalf("unexpected seed model: %+v", activeModel)
	}

	// Simulate 3 consecutive Elering failures -> exponential backoff 1m, 2m, 4m; 4th attempt falls back to porssisahko!
	var elCalls, psCalls, fmiCalls int
	a.energyClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.Contains(r.URL.Host, "elering"):
			elCalls++
			return makeHTTPResponse(503, "do-not-expose-this-body"), nil
		case strings.Contains(r.URL.Host, "porssisahko"):
			psCalls++
			return makeHTTPResponse(200, string(psRaw)), nil
		case strings.Contains(r.URL.Host, "fmi"):
			if strings.Contains(r.URL.Query().Get("storedquery_id"), "forecast") {
				fmiCalls++
			}
			return makeHTTPResponse(200, string(fmiRaw)), nil
		default:
			return makeHTTPResponse(404, ""), nil
		}
	})}
	wantDelays := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute}
	for i, want := range wantDelays {
		got := a.pollEnergyOnce(t.Context())
		if got != want {
			t.Fatalf("failure %d: got delay %v, want %v", i+1, got, want)
		}
		// Upstream error body must never be exposed in priceFeedError.
		snap := call(t, a, "GET", "/api/energy", "", 200, c, "")
		if strings.Contains(snap.Body.String(), "do-not-expose-this-body") {
			t.Fatal("leaked upstream error body")
		}
	}
	if elCalls != 3 || psCalls != 0 {
		t.Fatalf("expected 3 elering calls before fallback, got el=%d ps=%d", elCalls, psCalls)
	}

	// Capture a.changed channel BEFORE 4th poll to verify commit-before-notify!
	a.mu.Lock()
	ch := a.changed
	a.mu.Unlock()
	committedBeforeNotify := false
	doneWatch := make(chan struct{})
	go func() {
		defer close(doneWatch)
		<-ch
		stats, err := a.SpotPriceStats(t.Context(), "FI")
		if err == nil && stats.Count == 192 {
			committedBeforeNotify = true
		}
	}()

	// 4th attempt uses porssisahko fallback, succeeds, commits, then notifies.
	delayAfterSuccess := a.pollEnergyOnce(t.Context())
	<-doneWatch
	if !committedBeforeNotify {
		t.Fatal("SSE notify fired before spot prices were committed")
	}
	if psCalls != 1 || fmiCalls != 2 {
		t.Fatalf("expected fallback ps=1 and fmi=2, got ps=%d fmi=%d", psCalls, fmiCalls)
	}
	var fallback energySnapshot
	check(t, json.Unmarshal(call(t, a, "GET", "/api/energy", "", 200, c, "").Body.Bytes(), &fallback))
	if fallback.PriceSource != "elering" || len(fallback.Prices) == 0 || fallback.Prices[0].Source != "porssisahko" {
		t.Fatalf("snapshot did not distinguish preferred and actual feeds: %s (%d prices)", fallback.PriceSource, len(fallback.Prices))
	}
	// Fixture covers tomorrow (Dec 14 23:00Z = Dec 15 01:00 Helsinki), so normal 15m interval applies.
	if delayAfterSuccess != 15*time.Minute {
		t.Fatalf("expected 15m delay once tomorrow covered, got %v", delayAfterSuccess)
	}

	// Check 10m release-window delay when tomorrow is NOT covered yet.
	if d := nextEnergyPollDelay(fakeNow, false, 0); d != 10*time.Minute {
		t.Fatalf("expected 10m in 13:45-16:00 window without tomorrow prices, got %v", d)
	}

	// Ensure readings retention NEVER deletes spot_prices.
	check(t, a.retain(t.Context(), time.Now().Add(4000*24*time.Hour)))
	st, err := a.SpotPriceStats(t.Context(), "FI")
	check(t, err)
	if st.Count != 192 {
		t.Fatalf("retention should not affect spot_prices, got %d", st.Count)
	}

	// Also test Elering backfill skips already-covered chunks and fetches missing chunks.
	_ = elRaw
	check(t, a.Close())

	// Reopen DB (restart persistence check).
	b := boot(t, dbPath, "admin-pass")
	st2, err := b.SpotPriceStats(t.Context(), "FI")
	check(t, err)
	if st2.Count != 192 {
		t.Fatalf("spot prices did not survive restart: got %d", st2.Count)
	}
	fc2, err := b.ForecastIssued(t.Context(), "")
	check(t, err)
	if fc2 == 0 {
		t.Fatal("forecast did not survive restart")
	}
}

func TestSensorRolesHiddenPolicyStaleAndCSRF(t *testing.T) {
	a := isolated(t)
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, helsinkiLoc).Unix()
	a.nowFn = func() time.Time { return time.Unix(now, 0) }

	// Seed 3 sensors via gateway packet.
	pkt := fmt.Sprintf(`{"data":{"gw_mac":"GW","tags":{
		"OUT1":{"id":"OUT1","temperature":-15.0,"humidity":80,"pressure":101300,"timestamp":%d},
		"IN1":{"id":"IN1","temperature":14.0,"humidity":45,"pressure":101300,"timestamp":%d},
		"IN2":{"id":"IN2","temperature":16.0,"humidity":45,"pressure":101300,"timestamp":%d}
	}}}`, now-60, now-60, now-60)
	post(t, a, pkt, 200)

	c, csrf := signIn(t, a)
	_, otherCSRF := signIn(t, a)

	// CSRF and auth check on all admin energy endpoints.
	for _, path := range []string{"/api/admin/energy", "/api/admin/energy/fit", "/api/admin/energy/activate"} {
		call(t, a, "POST", path, "{}", 401, nil, csrf)
		call(t, a, "POST", path, "{}", 403, c, "")
		call(t, a, "POST", path, "{}", 403, c, otherCSRF)
	}
	call(t, a, "GET", "/api/admin/energy", "", 401, nil, "")
	uploadMultipart(t, a, "/api/admin/energy/import?dry_run=1", "a.csv", []byte("start,kwh\n"), 403, c, "")

	fresh := call(t, a, "GET", "/api/admin/energy", "", 200, c, "")
	if !strings.Contains(fresh.Body.String(), `"public_visible":false`) {
		t.Fatalf("energy must start hidden from signed-out visitors: %s", fresh.Body.String())
	}

	// Enable energy & insert prices from fixture.
	call(t, a, "POST", "/api/admin/energy", `{"enabled":true,"public_visible":true,"area":"FI","price_source":"elering","forecast_source":"","vat_percent":25.5,"margin_c":0.5,"transfer_day_c":4.0,"tax_c":2.8,"comfort_floor":10,"frost_floor":5}`, 200, c, csrf)
	elRaw, err := os.ReadFile("testdata/elering.json")
	check(t, err)
	elRows, err := parseEleringPrices(elRaw, "FI", now)
	check(t, err)
	check(t, a.saveSpotPricesTx(t.Context(), elRows))

	// Load current admin settings to edit sensors.
	admRes := call(t, a, "GET", "/api/admin", "", 200, c, "")
	var adm struct{ Settings settings }
	check(t, json.Unmarshal(admRes.Body.Bytes(), &adm))

	// Reject unknown sensors and one sensor on both sides.
	energyBody := func(choice string) string {
		return `{"enabled":true,"public_visible":true,"area":"FI","price_source":"elering","forecast_source":"","vat_percent":25.5,"margin_c":0.5,"transfer_day_c":4.0,"tax_c":2.8,"comfort_floor":10,"frost_floor":5` + choice + `}`
	}
	for _, bad := range []string{`,"outdoor_sensor":"NOPE"`, `,"indoor_sensors":["NOPE"]`, `,"outdoor_sensor":"IN1","indoor_sensors":["IN1"]`} {
		call(t, a, "POST", "/api/admin/energy", energyBody(bad), 400, c, csrf)
	}
	call(t, a, "POST", "/api/admin/energy", energyBody(`,"outdoor_sensor":"OUT1","indoor_sensors":["IN1","IN2"]`), 200, c, csrf)
	// A client that doesn't know the fields keeps the choices.
	call(t, a, "POST", "/api/admin/energy", energyBody(""), 200, c, csrf)

	// Hide the chosen outdoor sensor.
	goodCfg := adm.Settings
	for i := range goodCfg.Sensors {
		switch goodCfg.Sensors[i].Mac {
		case "OUT1":
			goodCfg.Sensors[i].Name = "SecretYard"
			goodCfg.Sensors[i].Hidden = true
		}
	}
	rawGood, _ := json.Marshal(goodCfg)
	call(t, a, "POST", "/api/admin/settings", string(rawGood), 200, c, csrf)
	if outdoorMACs, indoorMACs, err := a.roleMACs(t.Context(), "GW"); err != nil || len(outdoorMACs) != 0 || len(indoorMACs) != 2 {
		t.Fatalf("fits must not read hidden sensors: %v %v %v", outdoorMACs, indoorMACs, err)
	}

	// Public /api/energy MUST NOT expose hidden outdoor sensor or burn numbers!
	pubRes := call(t, a, "GET", "/api/energy", "", 200, nil, "")
	if strings.Contains(pubRes.Body.String(), "SecretYard") {
		t.Fatal("public /api/energy leaked hidden sensor name")
	}
	var pubSnap energySnapshot
	check(t, json.Unmarshal(pubRes.Body.Bytes(), &pubSnap))
	if pubSnap.Burn.Status != "configure_sensors" || pubSnap.Burn.NowKW != nil || pubSnap.Burn.OutdoorTemp != nil {
		t.Fatalf("hidden role sensor leaked to public: %+v", pubSnap.Burn)
	}

	// Admin /api/energy DOES see the estimate with usesHiddenSensor=true!
	adminSnapRes := call(t, a, "GET", "/api/energy", "", 200, c, "")
	var adminSnap energySnapshot
	check(t, json.Unmarshal(adminSnapRes.Body.Bytes(), &adminSnap))
	if adminSnap.Burn.Status != "ready" || adminSnap.Burn.NowKW == nil || !adminSnap.Burn.UsesHiddenSensor {
		t.Fatalf("admin should see estimate with hidden sensor: %+v", adminSnap.Burn)
	}
	// Seed model expected power: base 0.35 + 0.198 * (15 - (-15)) = 0.35 + 5.94 = 6.29 kW
	if math.Abs(*adminSnap.Burn.NowKW-6.29) > 0.05 {
		t.Fatalf("expected ~6.29 kW, got %f", *adminSnap.Burn.NowKW)
	}

	// Unhide OUT1 -> public now sees estimate, and seed model has coastingStatus = needs_calibration!
	for i := range goodCfg.Sensors {
		if goodCfg.Sensors[i].Mac == "OUT1" {
			goodCfg.Sensors[i].Hidden = false
		}
	}
	rawVis, _ := json.Marshal(goodCfg)
	call(t, a, "POST", "/api/admin/settings", string(rawVis), 200, c, csrf)
	pubRes2 := call(t, a, "GET", "/api/energy", "", 200, nil, "")
	var pubSnap2 energySnapshot
	check(t, json.Unmarshal(pubRes2.Body.Bytes(), &pubSnap2))
	if pubSnap2.Burn.Status != "ready" || pubSnap2.Burn.NowKW == nil || !pubSnap2.Burn.Uncalibrated {
		t.Fatalf("expected ready uncalibrated public burn: %+v", pubSnap2.Burn)
	}
	if pubSnap2.Timing.CoastingStatus != "needs_calibration" {
		t.Fatalf("seed model must hide coasting advice: %+v", pubSnap2.Timing.CoastingStatus)
	}

	// Advance clock past stale limit -> must return stale_outdoor with NO numeric estimate!
	a.nowFn = func() time.Time { return time.Unix(now+3600, 0) }
	staleRes := call(t, a, "GET", "/api/energy", "", 200, nil, "")
	var staleSnap energySnapshot
	check(t, json.Unmarshal(staleRes.Body.Bytes(), &staleSnap))
	if staleSnap.Burn.Status != "stale_outdoor" || staleSnap.Burn.NowKW != nil || staleSnap.Burn.TodayKWh != nil {
		t.Fatalf("stale sensor should produce no numbers: %+v", staleSnap.Burn)
	}

	// Test public_visible=false hides energy from public while keeping it visible to admin.
	call(t, a, "POST", "/api/admin/energy", `{"enabled":true,"public_visible":false,"area":"FI","price_source":"elering","forecast_source":"","vat_percent":25.5,"margin_c":0.5,"transfer_day_c":4.0,"tax_c":2.8,"comfort_floor":10,"frost_floor":5}`, 200, c, csrf)
	hidPub := call(t, a, "GET", "/api/energy", "", 200, nil, "")
	var hidSnap energySnapshot
	check(t, json.Unmarshal(hidPub.Body.Bytes(), &hidSnap))
	if hidSnap.Enabled || len(hidSnap.Prices) != 0 {
		t.Fatalf("public_visible=false should hide energy from public: %+v", hidSnap)
	}
	visAdm := call(t, a, "GET", "/api/energy", "", 200, c, "")
	var visSnap energySnapshot
	check(t, json.Unmarshal(visAdm.Body.Bytes(), &visSnap))
	if !visSnap.Enabled {
		t.Fatal("admin should still see energy when public_visible=false")
	}
}

func TestTimingWindowPeakMergeFlatGuardAndCoasting(t *testing.T) {
	baseTS := time.Date(2026, 1, 15, 0, 0, 0, 0, helsinkiLoc).Unix()
	cfg := db.EnergyConfig{
		Area:         "FI",
		VatPercent:   25.5,
		ComfortFloor: 10.0,
		FrostFloor:   5.0,
		MaxHeatKw:    sql.NullFloat64{Float64: 8, Valid: true},
	}
	checked := &tauCheck{Episodes: 4, EmpiricalTauHours: floatPtr(60)}
	capC := 12.0 // tau = 12 / 0.20 = 60 h
	model := thermalModel{BaseKW: 0.4, UAKWPerK: 0.20, CapacityKWhPerK: &capC}

	// 1. Flat-day guard: spread < 1.5 c/kWh -> all normal, flatDay=true, no peaks.
	var flatPrices []db.SpotPrice
	for i := 0; i < 96; i++ {
		st := baseTS + int64(i)*900
		flatPrices = append(flatPrices, db.SpotPrice{Area: "FI", Start: st, End: st + 900, EurMwh: 50.0 + float64(i%4), Source: "elering"})
	}
	slots, adv := buildTiming(timingInput{
		Now: baseTS, Config: cfg, Model: model, Prices: flatPrices,
		SensorsReady: true, OutdoorTempNow: -10, OutdoorLagNow: -10, IndoorTempNow: 15,
	})
	if !adv.FlatDay || len(adv.Peaks) != 0 {
		t.Fatalf("expected flat day with 0 peaks: %+v", adv)
	}
	for _, sl := range slots {
		if sl.Tier != "normal" {
			t.Fatalf("flat day slot must be normal, got %s", sl.Tier)
		}
	}

	// 2. Peaks with 15-min gap merge, cheapest window, and coasting vs preheat.
	// 24 hours: 01:00-04:00 cheap (10 EUR/MWh), 07:00-08:00 expensive (250), 08:00-08:15 dip (90),
	// 08:15-10:00 expensive (260), rest medium (90).
	var prices []db.SpotPrice
	for i := 0; i < 96; i++ {
		st := baseTS + int64(i)*900
		eur := 90.0
		switch {
		case i >= 4 && i < 16: // 01:00-04:00 cheap
			eur = 10.0
		case i >= 28 && i < 32: // 07:00-08:00 expensive
			eur = 250.0
		case i == 32: // 08:00-08:15 single 15-min dip (should merge!)
			eur = 90.0
		case i >= 33 && i < 40: // 08:15-10:00 expensive
			eur = 260.0
		}
		prices = append(prices, db.SpotPrice{Area: "FI", Start: st, End: st + 900, EurMwh: eur, Source: "elering"})
	}
	_, adv2 := buildTiming(timingInput{
		Now: baseTS, Config: cfg, Model: model, Prices: prices,
		SensorsReady: true, OutdoorTempNow: -15, OutdoorLagNow: -15, IndoorTempNow: 14.5, TauCheck: checked,
	})
	if adv2.FlatDay {
		t.Fatal("should not be flat day")
	}
	// Cheapest 3h window must be 01:00-04:00.
	var win3 *cheapestWindow
	for i := range adv2.Windows {
		if adv2.Windows[i].Hours == 3 {
			win3 = &adv2.Windows[i]
		}
	}
	if win3 == nil || win3.Start != baseTS+4*900 || win3.End != baseTS+16*900 {
		t.Fatalf("unexpected 3h cheapest window: %+v", win3)
	}
	if win3.Saving6kWEur <= 0 {
		t.Fatalf("expected positive 6kW saving, got %f", win3.Saving6kWEur)
	}
	// Merged peak must span 07:00-10:00 (180 min) as ONE peak!
	if len(adv2.Peaks) != 1 || adv2.Peaks[0].DurationMin != 180 {
		t.Fatalf("expected 1 merged 180m peak, got %+v", adv2.Peaks)
	}
	// With tau=60h, Tin=14.5, Tout=-15, comfort=10: t_coast = 60 * ln(29.5/25) = 9.93h > 3h -> coast!
	if adv2.Peaks[0].Coast == nil || adv2.Peaks[0].Coast.Mode != "coast" {
		t.Fatalf("expected coast advice, got %+v", adv2.Peaks[0].Coast)
	}
	if *adv2.Peaks[0].Coast.EndIndoorC <= 12.5 || *adv2.Peaks[0].Coast.EndIndoorC >= 14.0 {
		t.Fatalf("unexpected coast end indoor temp: %f", *adv2.Peaks[0].Coast.EndIndoorC)
	}

	// Moderate tau (30h, C=6.0) with Tin=11.0 -> t_coast = 30*ln(21/20) = 1.46h < 3h -> preheat ~+1.5 °C during 01:00-04:00!
	medC := 6.0
	modelMed := thermalModel{BaseKW: 0.4, UAKWPerK: 0.20, CapacityKWhPerK: &medC}
	medIn := timingInput{
		Now: baseTS, Config: cfg, Model: modelMed, Prices: prices,
		SensorsReady: true, OutdoorTempNow: -10, OutdoorLagNow: -10, IndoorTempNow: 11.0, TauCheck: checked,
	}
	medIn.Config.MaxHeatKw.Float64 = 15
	_, adv3 := buildTiming(medIn)
	if len(adv3.Peaks) != 1 || adv3.Peaks[0].Coast == nil || adv3.Peaks[0].Coast.Mode != "preheat" {
		t.Fatalf("expected preheat advice for building needing preheat, got %+v", adv3.Peaks[0].Coast)
	}
	if adv3.Peaks[0].Coast.PreheatStart == nil || *adv3.Peaks[0].Coast.PreheatStart != baseTS+4*900 {
		t.Fatalf("expected preheat in 01:00-04:00 cheap window, got %+v", adv3.Peaks[0].Coast)
	}

	if kwh := *adv3.Peaks[0].Coast.PreheatKWh; kwh < medC**adv3.Peaks[0].Coast.PreheatDeltaC || kwh > 15*3 {
		t.Fatalf("pre-heat energy %.1f kWh is outside storage plus losses within the cap", kwh)
	}
	medIn.Config.MaxHeatKw.Float64 = 1
	_, advCapped := buildTiming(medIn)
	if c := advCapped.Peaks[0].Coast; c == nil || c.Mode == "preheat" {
		t.Fatalf("a 1 kW heater cannot pre-heat this building in 3 h: %+v", c)
	}
	medIn.Config.MaxHeatKw.Valid = false
	_, advUncapped := buildTiming(medIn)
	if c := advUncapped.Peaks[0].Coast; c == nil || c.Mode == "preheat" {
		t.Fatalf("pre-heat must not be advised without a known heater size: %+v", c)
	}

	// Coasting needs a passed cool-down check: a mismatch or no check hides it but keeps peak timing.
	mismatch := &tauCheck{Episodes: 4, EmpiricalTauHours: floatPtr(160), Warning: "Metered cool-downs suggest 160 hours, compared with 60 hours in the model."}
	for _, tc := range []*tauCheck{mismatch, nil, {Warning: "No metered cool-downs to check heat storage yet."}} {
		_, advWarn := buildTiming(timingInput{
			Now: baseTS, Config: cfg, Model: model, Prices: prices,
			SensorsReady: true, OutdoorTempNow: -15, OutdoorLagNow: -15, IndoorTempNow: 14.5, TauCheck: tc,
		})
		if advWarn.CoastingStatus != "unverified" || (tc != nil && advWarn.TauWarning == "") {
			t.Fatalf("expected unverified coasting status for %+v: %+v", tc, advWarn)
		}
		if len(advWarn.Peaks) != 1 || advWarn.Peaks[0].Coast != nil || advWarn.Peaks[0].EstKWh <= 0 {
			t.Fatalf("expected hidden coasting advice with peak energy preserved: %+v", advWarn.Peaks)
		}
	}

	// A later peak coasts from the target the heating holds until then, not today's reading.
	_, advHeld := buildTiming(timingInput{
		Now: baseTS, Config: cfg, Model: model, Prices: prices,
		SensorsReady: true, OutdoorTempNow: -15, OutdoorLagNow: -15, IndoorTempNow: 10.2, ForecastIndoorC: floatPtr(14.5), TauCheck: checked,
	})
	if c := advHeld.Peaks[0].Coast; c == nil || c.Mode != "coast" {
		t.Fatalf("expected coasting from the held 14.5 °C target: %+v", c)
	}
}

func TestModelFitSyntheticParametersKneeOutliersAndTauCheck(t *testing.T) {
	// True parameters: base=0.40 kW, UA=0.22 kW/K, C=14.0 kWh/K, lag=6h
	trueBase, trueUA, trueC, trueLag := 0.40, 0.22, 14.0, 6.0
	startDay := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	var hours []hourlyJoin
	lagOut := -12.0
	for day := 0; day < 45; day++ {
		// Swing outdoor from -25 °C to +8 °C over 45 days.
		dayOutBase := -8.0 - 16.0*math.Cos(float64(day)*2*math.Pi/45.0)
		// Vary daily indoor temperature so C is identifiable.
		tInStart := 15.0 + 2.5*math.Sin(float64(day)*0.7)
		tInEnd := 15.0 + 2.5*math.Sin(float64(day+1)*0.7)
		// Give the validation forecast a known thermostat setting to identify lag.
		if day >= 27 && day < 36 {
			tInStart, tInEnd = defaultUnoccupiedTempC, defaultUnoccupiedTempC
		}
		for h := 0; h < 24; h++ {
			ts := startDay + int64(day*24+h)*3600
			tOut := dayOutBase + 2.0*math.Sin(float64(h)*2*math.Pi/24.0)
			if day == 0 && h == 0 {
				lagOut = tOut
			} else {
				lagOut = ewmaStep(lagOut, tOut, 1.0, trueLag)
			}
			frac0 := float64(h) / 24.0
			frac1 := float64(h+1) / 24.0
			tIn0 := tInStart + (tInEnd-tInStart)*frac0
			tIn1 := tInStart + (tInEnd-tInStart)*frac1
			tInMean := 0.5 * (tIn0 + tIn1)
			dTin := tIn1 - tIn0
			kwh := trueBase + max(0.0, trueUA*(tInMean-lagOut)+trueC*dTin)
			// Inject 1 extreme outlier day (day 10: +45 kWh sauna/EV spike) to verify Huber robustness & |z|>3 flag.
			if day == 10 && h == 18 {
				kwh += 45.0
			}
			hours = append(hours, hourlyJoin{
				HourStart: ts, KWh: kwh, Tout: tOut, Tin: tInMean, TinFirst: tIn0, TinLast: tIn1,
			})
		}
	}

	res, err := fitFromHourly(hours, fitOptions{ManualTargets: true})
	check(t, err)
	if !res.OK || res.Candidate == nil {
		t.Fatalf("fit failed: %+v", res)
	}
	cand := res.Candidate
	if math.Abs(cand.BaseKW-trueBase) > 0.08 {
		t.Fatalf("base mismatch: got %.3f, want %.3f", cand.BaseKW, trueBase)
	}
	if math.Abs(cand.UAKWPerK-trueUA) > 0.015 {
		t.Fatalf("UA mismatch: got %.4f, want %.4f", cand.UAKWPerK, trueUA)
	}
	if cand.CapacityKWhPerK == nil || math.Abs(*cand.CapacityKWhPerK-trueC) > 2.0 {
		t.Fatalf("C mismatch: got %v, want %.1f", cand.CapacityKWhPerK, trueC)
	}
	if cand.LagHours != trueLag {
		t.Fatalf("lag mismatch: got %.0f, want %.0f", cand.LagHours, trueLag)
	}
	if cand.R2 == nil || *cand.R2 < 0.90 || cand.CVRMSE == nil || *cand.CVRMSE > 10.0 {
		t.Fatalf("unexpected fit quality: R2=%v CVRMSE=%v", cand.R2, cand.CVRMSE)
	}
	if res.HoldoutR2 == nil || *res.HoldoutR2 < 0.95 || res.HoldoutRMSE == nil {
		t.Fatalf("unexpected holdout metrics: R2=%v RMSE=%v", res.HoldoutR2, res.HoldoutRMSE)
	}
	_, wantValEnd := splitModelDays(len(res.DailyPoints))
	for i, pt := range res.DailyPoints {
		if pt.Holdout != (i >= wantValEnd) {
			t.Fatalf("day %d holdout flag %v, want %v", i, pt.Holdout, i >= wantValEnd)
		}
	}
	if !res.DailyPoints[10].Flagged {
		t.Fatalf("expected outlier day 10 to be flagged |z|>3, got z=%.2f", res.DailyPoints[10].ZScore)
	}

	// Verify final 20% test block never leaks into lag or knee selection.
	var leakHours []hourlyJoin
	lagOut = -12.0
	for day := 0; day < 50; day++ {
		dayOutBase := -12.0 - 17.0*math.Cos(float64(day)*2*math.Pi/15.0)
		for h := 0; h < 24; h++ {
			ts := startDay + int64(day*24+h)*3600
			tOut := dayOutBase + 2.0*math.Sin(float64(h)*2*math.Pi/24.0)
			if day == 0 && h == 0 {
				lagOut = tOut
			} else {
				lagOut = ewmaStep(lagOut, tOut, 1.0, trueLag)
			}
			tIn := 16.0
			kwh := trueBase + max(0.0, trueUA*(tIn-lagOut))
			leakHours = append(leakHours, hourlyJoin{
				HourStart: ts, KWh: kwh, Tout: tOut, Tin: tIn, TinFirst: tIn, TinLast: tIn,
			})
		}
	}
	cleanRes, err := fitFromHourly(leakHours, fitOptions{UnoccupiedTempC: 16, OccupiedTempC: 21})
	check(t, err)
	if !cleanRes.OK || cleanRes.Candidate == nil || cleanRes.Candidate.LagHours != trueLag || cleanRes.Candidate.KneeC != nil {
		t.Fatalf("unexpected clean baseline fit: %+v", cleanRes.Candidate)
	}
	// Perturb only the final 20% test block (days 40..49) with a strong cold knee and 24h lag.
	perturbed := append([]hourlyJoin(nil), leakHours...)
	lag24 := computeLagMap(perturbed, 24.0)
	_, testStartIdx := splitModelDays(50)
	testCutoff := startDay + int64(testStartIdx)*86400
	for i := range perturbed {
		if perturbed[i].HourStart < testCutoff {
			continue
		}
		tl := lag24[perturbed[i].HourStart]
		loss := trueUA * (perturbed[i].Tin - tl)
		if tl < -15.0 {
			loss += 0.50 * (-15.0 - tl)
		}
		perturbed[i].KWh = trueBase + max(0.0, loss)
	}
	pertRes, err := fitFromHourly(perturbed, fitOptions{UnoccupiedTempC: 16, OccupiedTempC: 21})
	check(t, err)
	if !pertRes.OK || pertRes.Candidate == nil {
		t.Fatalf("perturbed fit failed: %+v", pertRes)
	}
	if pertRes.Candidate.LagHours != cleanRes.Candidate.LagHours {
		t.Fatalf("test block leaked into lag selection: got %.0fh, want %.0fh", pertRes.Candidate.LagHours, cleanRes.Candidate.LagHours)
	}
	if pertRes.Candidate.KneeC != nil {
		t.Fatalf("test block leaked into knee selection: got %v, want nil", *pertRes.Candidate.KneeC)
	}
	if pertRes.HoldoutRMSE == nil || *pertRes.HoldoutRMSE <= *cleanRes.HoldoutRMSE+5.0 {
		t.Fatalf("expected untouched test RMSE to reflect test perturbation: clean=%v perturbed=%v", cleanRes.HoldoutRMSE, pertRes.HoldoutRMSE)
	}

	// Verify 4-fold inner CV path (valEnd >= 56) also never leaks the untouched final 20% test block.
	var longLeak []hourlyJoin
	lagOut = -12.0
	for day := 0; day < 120; day++ {
		dayOutBase := -10.0 - 15.0*math.Cos(float64(day)*2*math.Pi/20.0)
		for h := 0; h < 24; h++ {
			ts := startDay + int64(day*24+h)*3600
			tOut := dayOutBase + 2.0*math.Sin(float64(h)*2*math.Pi/24.0)
			if day == 0 && h == 0 {
				lagOut = tOut
			} else {
				lagOut = ewmaStep(lagOut, tOut, 1.0, trueLag)
			}
			tIn := 16.0
			longLeak = append(longLeak, hourlyJoin{
				HourStart: ts, KWh: trueBase + max(0.0, trueUA*(tIn-lagOut)), Tout: tOut, Tin: tIn, TinFirst: tIn, TinLast: tIn,
			})
		}
	}
	longClean, err := fitFromHourly(longLeak, fitOptions{UnoccupiedTempC: 16, OccupiedTempC: 21})
	check(t, err)
	longPert := append([]hourlyJoin(nil), longLeak...)
	longLag24 := computeLagMap(longPert, 24.0)
	_, longValEnd := splitModelDays(120)
	longCutoff := startDay + int64(longValEnd)*86400
	for i := range longPert {
		if longPert[i].HourStart < longCutoff {
			continue
		}
		tl := longLag24[longPert[i].HourStart]
		loss := trueUA * (longPert[i].Tin - tl)
		if tl < -15.0 {
			loss += 0.50 * (-15.0 - tl)
		}
		longPert[i].KWh = trueBase + max(0.0, loss)
	}
	longPertRes, err := fitFromHourly(longPert, fitOptions{UnoccupiedTempC: 16, OccupiedTempC: 21})
	check(t, err)
	if longPertRes.Candidate.LagHours != longClean.Candidate.LagHours || longPertRes.Candidate.KneeC != nil {
		t.Fatalf("4-fold inner CV leaked test block: clean=%+v pert=%+v", longClean.Candidate, longPertRes.Candidate)
	}

	// Verify a single outlier day inside the validation block does not hijack lag selection.
	valOutlier := append([]hourlyJoin(nil), leakHours...)
	trainEndIdx, _ := splitModelDays(50)
	valSpikeDay := startDay + int64(trainEndIdx+2)*86400
	for i := range valOutlier {
		if valOutlier[i].HourStart == valSpikeDay+18*3600 {
			valOutlier[i].KWh += 60.0
		}
	}
	valOutRes, err := fitFromHourly(valOutlier, fitOptions{UnoccupiedTempC: 16, OccupiedTempC: 21})
	check(t, err)
	if !valOutRes.OK || valOutRes.Candidate == nil || valOutRes.Candidate.LagHours != trueLag {
		t.Fatalf("validation outlier hijacked lag selection: got %+v, want lag %.0fh", valOutRes.Candidate, trueLag)
	}

	// Cold knee recovery: true UA=0.18 above -15 °C, steeper UA_cold=0.38 below -15 °C!
	var kneeHours []hourlyJoin
	for day := 0; day < 45; day++ {
		// Cover -30 °C to +5 °C in both train and holdout (period 15 days so holdout also sees cold days)
		dayOut := -12.0 - 17.0*math.Cos(float64(day)*2*math.Pi/15.0)
		for h := 0; h < 24; h++ {
			ts := startDay + int64(day*24+h)*3600
			tIn := 15.0
			loss := 0.18 * (tIn - dayOut)
			if dayOut < -15.0 {
				loss += (0.38 - 0.18) * (-15.0 - dayOut)
			}
			kneeHours = append(kneeHours, hourlyJoin{
				HourStart: ts, KWh: 0.35 + loss, Tout: dayOut, Tin: tIn, TinFirst: tIn, TinLast: tIn,
			})
		}
	}
	kneeRes, err := fitFromHourly(kneeHours, fitOptions{UnoccupiedTempC: 15, OccupiedTempC: 21})
	check(t, err)
	if !kneeRes.OK || kneeRes.Candidate == nil || kneeRes.Candidate.KneeC == nil || kneeRes.Candidate.UAColdKWPerK == nil {
		t.Fatalf("expected cold knee to be detected and accepted: %+v", kneeRes.Candidate)
	}
	if *kneeRes.Candidate.UAColdKWPerK <= kneeRes.Candidate.UAKWPerK+0.10 {
		t.Fatalf("expected steeper cold UA, got ua=%.3f ua_cold=%.3f", kneeRes.Candidate.UAKWPerK, *kneeRes.Candidate.UAColdKWPerK)
	}

	// Insufficient data guard: only 10 days -> must return insufficient=true.
	shortRes, err := fitFromHourly(hours[:10*24], fitOptions{})
	check(t, err)
	if shortRes.OK || !shortRes.Insufficient || shortRes.Candidate != nil {
		t.Fatalf("expected insufficient data guard on 10 days: %+v", shortRes)
	}

	// Solar gain recovery with latitude (and disabled when latitude is nil).
	lat65 := 65.0
	trueSolar := 1.50
	var solarHours []hourlyJoin
	for day := 0; day < 210; day++ {
		dayTS := startDay + int64(day)*86400
		dayOut := 2.0 - 15.0*math.Cos(float64(day)*2*math.Pi/365.0)
		irrad := solarMeanIrradianceKWM2(dayTS, &lat65)
		for h := 0; h < 24; h++ {
			ts := dayTS + int64(h)*3600
			tOut := dayOut + 1.5*math.Sin(float64(h)*2*math.Pi/24.0)
			tIn := 16.0
			heat := max(0.0, 0.20*(tIn-tOut)-trueSolar*irrad)
			solarHours = append(solarHours, hourlyJoin{
				HourStart: ts, KWh: 0.45 + heat, Tout: tOut, Tin: tIn, TinFirst: tIn, TinLast: tIn,
			})
		}
	}
	solOn, err := fitFromHourly(solarHours, fitOptions{UnoccupiedTempC: 16, OccupiedTempC: 21, Latitude: &lat65})
	check(t, err)
	if !solOn.OK || solOn.Candidate == nil || math.Abs(solOn.Candidate.SolarGainKWPerKWM2-trueSolar) > 0.25 {
		t.Fatalf("expected solar gain ~%.2f, got %+v", trueSolar, solOn.Candidate)
	}
	if math.Abs(solOn.Candidate.BaseKW-0.45) > 0.10 || math.Abs(solOn.Candidate.UAKWPerK-0.20) > 0.02 {
		t.Fatalf("solar fit distorted base/UA: %+v", solOn.Candidate)
	}
	solOff, err := fitFromHourly(solarHours, fitOptions{UnoccupiedTempC: 16, OccupiedTempC: 21})
	check(t, err)
	if !solOff.OK || solOff.Candidate == nil || solOff.Candidate.SolarGainKWPerKWM2 != 0 {
		t.Fatalf("expected zero solar gain without latitude: %+v", solOff.Candidate)
	}

	// Latent occupancy EM on missing-indoor history + observed occupancy load without test leakage.
	var occHours []hourlyJoin
	for day := 0; day < 240; day++ {
		dayTS := startDay + int64(day)*86400
		dayOut := -4.0 - 10.0*math.Cos(float64(day)*2*math.Pi/60.0)
		missingIn := day < 120
		occupied := (day % 4) == 0
		tInTrue := 14.0
		occLoad := 0.0
		if occupied {
			tInTrue = 20.0
			occLoad = 0.60
		}
		for h := 0; h < 24; h++ {
			ts := dayTS + int64(h)*3600
			kwh := 0.35 + occLoad + max(0.0, 0.20*(tInTrue-dayOut))
			hj := hourlyJoin{
				HourStart: ts, KWh: kwh, Tout: dayOut, MissingIndoor: missingIn,
			}
			if !missingIn {
				hj.Tin, hj.TinFirst, hj.TinLast = tInTrue, tInTrue, tInTrue
			}
			occHours = append(occHours, hj)
		}
	}
	occRes, err := fitFromHourly(occHours, fitOptions{UnoccupiedTempC: 14.0, OccupiedTempC: 20.0})
	check(t, err)
	if !occRes.OK || occRes.Candidate == nil || occRes.Candidate.CVRMSE == nil || *occRes.Candidate.CVRMSE > 8.0 {
		t.Fatalf("expected accurate EM+occupancy fit: %+v", occRes)
	}
	if math.Abs(occRes.Candidate.UAKWPerK-0.20) > 0.02 || math.Abs(occRes.Candidate.OccKW-0.60) > 0.15 {
		t.Fatalf("expected UA~0.20 and OccKW~0.60, got %+v", occRes.Candidate)
	}

	var cooling []hourlyJoin
	for i := range 6 {
		tin := 20 - float64(i)*0.25
		cooling = append(cooling, hourlyJoin{HourStart: startDay + int64(i)*3600, Tout: 0, Tin: tin, TinFirst: tin, TinLast: tin - 0.25, KWh: 0.2*tin - 1})
	}
	model := energyModelSummary{UAKWPerK: 0.2, TauHours: floatPtr(20)}
	tc := meteredCooldown(cooling, model, fitOptions{})
	if tc.Episodes != 1 || tc.EmpiricalTauHours == nil || math.Abs(*tc.EmpiricalTauHours-20) > 0.01 || tc.Warning != "" {
		t.Fatalf("incorrect metered balance %+v", tc)
	}
	model.TauHours = floatPtr(40)
	if meteredCooldown(cooling, model, fitOptions{}).Warning == "" {
		t.Fatal("expected disagreement warning")
	}
}

func TestHourlyCoveredTempsCadenceWeightingAndOutage(t *testing.T) {
	a := isolated(t)
	ctx := t.Context()
	base := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC).Unix()

	tx, err := a.BeginTx(ctx, nil)
	check(t, err)
	q := a.WithTx(tx)
	check(t, q.Register(ctx, "S20"))
	check(t, q.Register(ctx, "S33"))
	check(t, q.Register(ctx, "SBURST"))
	stmt, err := tx.Prepare("INSERT INTO readings(mac, measured, received, temperature, humidity, pressure, provisional) VALUES(?,?,?,?,50,101.3,0)")
	check(t, err)

	// 20-minute cadence for 4 hours, then a 2-hour outage, then resume.
	for ts := base - 1200; ts <= base+8*3600; ts += 1200 {
		if ts >= base+4*3600+600 && ts < base+6*3600+600 {
			continue
		}
		_, err = stmt.Exec("S20", ts, ts, 10.0)
		check(t, err)
	}
	// 33-minute cadence across 4 hours.
	for ts := base - 1980; ts <= base+5*3600; ts += 1980 {
		_, err = stmt.Exec("S33", ts, ts, 5.0)
		check(t, err)
	}
	// Bursty hour: 5 readings in the first 4 minutes at 10 °C, then 20 °C across the remaining 56 minutes.
	burstPts := [][2]int64{
		{base, 10}, {base + 60, 10}, {base + 120, 10}, {base + 180, 10}, {base + 240, 10},
		{base + 300, 20}, {base + 1800, 20}, {base + 3600, 20},
	}
	for _, p := range burstPts {
		_, err = stmt.Exec("SBURST", p[0], p[0], float64(p[1]))
		check(t, err)
	}
	check(t, stmt.Close())
	check(t, tx.Commit())

	h20, err := a.hourlyCoveredTemps(ctx, []string{"S20"}, base, base+8*3600, 3600)
	check(t, err)
	for _, want := range []int64{0, 1, 2, 3, 7} {
		if _, ok := h20[base+want*3600]; !ok {
			t.Fatalf("20-min sensor dropped covered hour %d", want)
		}
	}
	if _, ok := h20[base+5*3600]; ok {
		t.Fatal("20-min sensor kept uncovered 2-hour outage hour")
	}

	h33, err := a.hourlyCoveredTemps(ctx, []string{"S33"}, base, base+4*3600, 3600)
	check(t, err)
	if len(h33) != 4 {
		t.Fatalf("33-min sensor covered %d/4 hours, want 4", len(h33))
	}

	hBurst, err := a.hourlyCoveredTemps(ctx, []string{"SBURST"}, base, base+3600, 3600)
	check(t, err)
	agg, ok := hBurst[base]
	if !ok {
		t.Fatal("bursty hour unexpectedly dropped")
	}
	// Unweighted mean would be 13.75 °C; time-weighted trapezoidal mean is ~19.2 °C.
	if agg.mean < 18.5 || agg.mean > 19.8 {
		t.Fatalf("expected time-weighted mean ~19.2 °C, got %.2f °C", agg.mean)
	}
}

func TestMeterCSVEdgeCasesAndBackfill(t *testing.T) {
	a := isolated(t)
	c, csrf := signIn(t, a)

	// 1. Fingrid Datahub CSV with UTF-8 BOM, semicolons, decimal comma, UTC ISO, 15-min resolution.
	datahub := "\xEF\xBB\xBFMittauspiste;123456\r\n" +
		"Alkuaika;Määrä (kWh)\r\n" +
		"2026-01-10T00:00:00Z;1,25\r\n" +
		"2026-01-10T00:15:00Z;1,50\r\n" +
		"2026-01-10T00:45:00Z;2,00\r\n" // 15-min gap at 00:30!
	wPrev := uploadMultipart(t, a, "/api/admin/energy/import?dry_run=1", "datahub.csv", []byte(datahub), 200, c, csrf)
	var prev meterImportResult
	check(t, json.Unmarshal(wPrev.Body.Bytes(), &prev))
	if !prev.DryRun || prev.Committed || prev.Rows != 3 || prev.ResolutionSec != 900 || prev.Gaps != 1 || math.Abs(prev.TotalKWh-4.75) > 1e-6 {
		t.Fatalf("unexpected Datahub preview: %+v", prev)
	}

	// Commit + duplicate rejection.
	wCommit := uploadMultipart(t, a, "/api/admin/energy/import", "datahub.csv", []byte(datahub), 200, c, csrf)
	var committed meterImportResult
	check(t, json.Unmarshal(wCommit.Body.Bytes(), &committed))
	if !committed.Committed || committed.ImportID == nil {
		t.Fatalf("expected committed import: %+v", committed)
	}
	// Previewing duplicate reports duplicateFile=true and overlaps=3; committing returns 409.
	wDupPrev := uploadMultipart(t, a, "/api/admin/energy/import?dry_run=1", "datahub.csv", []byte(datahub), 200, c, csrf)
	var dupPrev meterImportResult
	check(t, json.Unmarshal(wDupPrev.Body.Bytes(), &dupPrev))
	if !dupPrev.DuplicateFile || dupPrev.Overlaps != 3 {
		t.Fatalf("expected duplicateFile=true and overlaps=3: %+v", dupPrev)
	}
	uploadMultipart(t, a, "/api/admin/energy/import", "datahub.csv", []byte(datahub), 409, c, csrf)

	// 2. Repeated October DST hour: pair succeeds; lone ambiguous hour rejected 400.
	octOK := "start,end,consumption\n" +
		"25.10.2026 02:00,25.10.2026 03:00,\"2,1\"\n" +
		"25.10.2026 03:00,25.10.2026 04:00,\"2,3\"\n" +
		"25.10.2026 03:00,25.10.2026 04:00,\"2,4\"\n" +
		"25.10.2026 04:00,25.10.2026 05:00,\"2,5\"\n"
	parsedOct, err := parseMeterFile("oct.csv", []byte(octOK))
	check(t, err)
	if len(parsedOct.Rows) != 4 || parsedOct.Gaps != 0 {
		t.Fatalf("unexpected Oct DST parse: %+v", parsedOct)
	}
	if parsedOct.Rows[2].Start-parsedOct.Rows[1].Start != 3600 || parsedOct.Rows[1].End != parsedOct.Rows[2].Start {
		t.Fatalf("repeated October pair not contiguous 1h slots: %+v %+v", parsedOct.Rows[1], parsedOct.Rows[2])
	}

	var octQuarters strings.Builder
	octQuarters.WriteString("start,end,consumption\n")
	for range 2 {
		for _, q := range [][2]string{{"03:00", "03:15"}, {"03:15", "03:30"}, {"03:30", "03:45"}, {"03:45", "04:00"}} {
			fmt.Fprintf(&octQuarters, "25.10.2026 %s,25.10.2026 %s,1\n", q[0], q[1])
		}
	}
	parsedQ, err := parseMeterFile("oct-quarters.csv", []byte(octQuarters.String()))
	check(t, err)
	if len(parsedQ.Rows) != 8 || parsedQ.Gaps != 0 || parsedQ.Rows[3].End != parsedQ.Rows[4].Start || parsedQ.Rows[7].End-parsedQ.Rows[0].Start != 7200 {
		t.Fatalf("repeated October quarters must tile two hours: %+v", parsedQ.Rows)
	}

	octAmbiguous := "start,end,consumption\n" +
		"25.10.2026 02:00,25.10.2026 03:00,\"2,1\"\n" +
		"25.10.2026 03:00,25.10.2026 04:00,\"2,3\"\n" +
		"25.10.2026 04:00,25.10.2026 05:00,\"2,5\"\n"
	if _, err := parseMeterFile("oct-bad.csv", []byte(octAmbiguous)); err == nil {
		t.Fatal("expected ambiguous repeated October hour to be rejected")
	}

	// Nonexistent spring-forward hour rejected.
	marBad := "start,consumption\n29.3.2026 03:00,2.0\n"
	if _, err := parseMeterFile("mar-bad.csv", []byte(marBad)); err == nil {
		t.Fatal("expected nonexistent March DST hour to be rejected")
	}

	// 3. Oversized upload (> 5 MiB) rejected with 413.
	huge := bytes.Repeat([]byte("a"), meterMaxUploadBytes+1024)
	uploadMultipart(t, a, "/api/admin/energy/import?dry_run=1", "huge.csv", huge, 413, c, csrf)

	// 4. Elering backfill fetches only missing chunks via stub transport.
	var backfillCalls int
	a.energyClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		backfillCalls++
		return makeHTTPResponse(200, `{"success":true,"data":{"fi":[
			{"timestamp":1768003200,"price":80.0},
			{"timestamp":1768006800,"price":90.0}
		]}}`), nil
	})}
	nIns, err := a.backfillEleringPrices(t.Context(), "FI", 1768003200, 1768010400)
	check(t, err)
	if nIns != 2 || backfillCalls != 1 {
		t.Fatalf("expected 2 backfilled rows in 1 call, got %d in %d", nIns, backfillCalls)
	}
	// Running backfill again over already-covered range must make 0 additional calls!
	nIns2, err := a.backfillEleringPrices(t.Context(), "FI", 1768003200, 1768010400)
	check(t, err)
	if nIns2 != 0 || backfillCalls != 1 {
		t.Fatalf("expected covered chunk skipped, got n=%d calls=%d", nIns2, backfillCalls)
	}
}

const (
	meterFilesEnv        = "RUUVIDASH_TEST_METER_FILES"
	historyMeterFilesEnv = "RUUVIDASH_TEST_HISTORY_METER_FILES"
	sensorDBEnv          = "RUUVIDASH_TEST_SENSOR_DB"
	outdoorMACEnv        = "RUUVIDASH_TEST_OUTDOOR_MAC"
	indoorMACsEnv        = "RUUVIDASH_TEST_INDOOR_MACS"
	weatherCSVEnv        = "RUUVIDASH_TEST_WEATHER_CSV"
	latitudeEnv          = "RUUVIDASH_TEST_LATITUDE"
)

// localEnv reads a setting from the environment, falling back to the ignored .env.local.
func localEnv(key string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	data, err := os.ReadFile(".env.local")
	if err != nil {
		return ""
	}
	for line := range strings.Lines(string(data)) {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && strings.TrimSpace(k) == key {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return ""
}

func splitCSVEnv(raw string) []string {
	var out []string
	for p := range strings.SplitSeq(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func summaryToThermalModel(s energyModelSummary) thermalModel {
	return thermalModel{
		ID:                 s.ID,
		Created:            s.Created,
		Kind:               s.Kind,
		FittedFrom:         s.FittedFrom,
		FittedTo:           s.FittedTo,
		BaseKW:             s.BaseKW,
		UAKWPerK:           s.UAKWPerK,
		KneeC:              s.KneeC,
		UAColdKWPerK:       s.UAColdKWPerK,
		CapacityKWhPerK:    s.CapacityKWhPerK,
		LagHours:           s.LagHours,
		SolarGainKWPerKWM2: s.SolarGainKWPerKWM2,
		OccKW:              s.OccKW,
		ResidualSDKWhDay:   s.ResidualSDKWhDay,
		R2:                 s.R2,
		CVRMSE:             s.CVRMSE,
		WeeklyCVRMSE:       s.WeeklyCVRMSE,
		Days:               s.Days,
		Active:             s.Active,
	}
}

type modelEvalMetrics struct {
	Days          int
	Weeks         int
	R2            float64
	RMSE          float64
	CVRMSE        float64
	WeeklyCVRMSE  *float64
	Bias          float64
	Top5SSEShare  float64
	Top10SSEShare float64
}

func computeEvalMetrics(days []dailySample, actual, pred []float64) modelEvalMetrics {
	if len(actual) == 0 || len(actual) != len(pred) || len(days) != len(actual) {
		return modelEvalMetrics{}
	}
	rmse := rmseSlice(actual, pred)
	meanAct := meanSlice(actual)
	cv := math.NaN()
	if meanAct > 0 {
		cv = (rmse / meanAct) * 100.0
	}
	wCV, nWeeks := weeklyCVRMSE(days, actual, pred)
	var biasSum, ssRes float64
	sqErrs := make([]float64, len(actual))
	for i := range actual {
		e := pred[i] - actual[i]
		biasSum += e
		sq := e * e
		sqErrs[i] = sq
		ssRes += sq
	}
	sort.Slice(sqErrs, func(i, j int) bool { return sqErrs[i] > sqErrs[j] })
	topShare := func(k int) float64 {
		if ssRes <= 0 {
			return 0
		}
		var s float64
		for i := 0; i < min(k, len(sqErrs)); i++ {
			s += sqErrs[i]
		}
		return (s / ssRes) * 100.0
	}
	return modelEvalMetrics{
		Days:          len(actual),
		Weeks:         nWeeks,
		R2:            r2Slice(actual, pred),
		RMSE:          rmse,
		CVRMSE:        cv,
		WeeklyCVRMSE:  wCV,
		Bias:          biasSum / float64(len(actual)),
		Top5SSEShare:  topShare(5),
		Top10SSEShare: topShare(10),
	}
}

func formatWeeklyCV(v *float64) string {
	if v == nil {
		return "n/a"
	}
	return fmt.Sprintf("%.1f%%", *v)
}

func formatModelParams(s energyModelSummary) string {
	kneeStr := "none"
	if s.KneeC != nil && s.UAColdKWPerK != nil {
		kneeStr = fmt.Sprintf("%.0f°C(%.2f kWh/d/K)", *s.KneeC, 24.0*(*s.UAColdKWPerK))
	}
	cStr, tauStr := "none", "none"
	if s.CapacityKWhPerK != nil {
		cStr = fmt.Sprintf("%.2f kWh/K", *s.CapacityKWhPerK)
	}
	if s.TauHours != nil {
		tauStr = fmt.Sprintf("%.1fh", *s.TauHours)
	}
	return fmt.Sprintf("UA=%.2f kWh/d/K base=%.3f kW solar=%.2f occ=%.2f lag=%.0fh knee=%s C=%s tau=%s",
		24.0*s.UAKWPerK, s.BaseKW, s.SolarGainKWPerKWM2, s.OccKW, s.LagHours, kneeStr, cStr, tauStr)
}

func assertUniversalMetrics(t *testing.T, label string, m modelEvalMetrics, s *energyModelSummary) {
	t.Helper()
	if m.Days == 0 {
		t.Fatalf("%s: empty evaluation set", label)
	}
	for name, v := range map[string]float64{"R2": m.R2, "RMSE": m.RMSE, "CVRMSE": m.CVRMSE, "bias": m.Bias} {
		if !isFinite(v) {
			t.Fatalf("%s: non-finite %s = %v", label, name, v)
		}
	}
	if m.WeeklyCVRMSE != nil && (!isFinite(*m.WeeklyCVRMSE) || *m.WeeklyCVRMSE < 0) {
		t.Fatalf("%s: invalid weekly CV(RMSE) = %v", label, *m.WeeklyCVRMSE)
	}
	if s == nil {
		return
	}
	if !isFinite(s.UAKWPerK) || s.UAKWPerK <= 0 {
		t.Fatalf("%s: expected positive finite UA, got %v", label, s.UAKWPerK)
	}
	if !isFinite(s.BaseKW) || s.BaseKW < 0 {
		t.Fatalf("%s: expected non-negative finite base, got %v", label, s.BaseKW)
	}
	if !isFinite(s.SolarGainKWPerKWM2) || s.SolarGainKWPerKWM2 < 0 {
		t.Fatalf("%s: expected non-negative finite solar gain, got %v", label, s.SolarGainKWPerKWM2)
	}
	if !isFinite(s.OccKW) || s.OccKW < 0 {
		t.Fatalf("%s: expected non-negative finite occ kW, got %v", label, s.OccKW)
	}
	if !isFinite(s.LagHours) || s.LagHours < 0 {
		t.Fatalf("%s: expected non-negative finite lag, got %v", label, s.LagHours)
	}
	if s.CapacityKWhPerK != nil && (!isFinite(*s.CapacityKWhPerK) || *s.CapacityKWhPerK <= 0) {
		t.Fatalf("%s: invalid capacity %v", label, *s.CapacityKWhPerK)
	}
	if s.TauHours != nil && (!isFinite(*s.TauHours) || *s.TauHours <= 0) {
		t.Fatalf("%s: invalid tau %v", label, *s.TauHours)
	}
}

type readingRow struct {
	mac      string
	measured int64
	received int64
	temp     float64
	hum      float64
	pres     float64
}

func insertReadingsBatched(t *testing.T, tx *sql.Tx, rows []readingRow) {
	t.Helper()
	const batchSize = 200
	for start := 0; start < len(rows); start += batchSize {
		end := min(start+batchSize, len(rows))
		chunk := rows[start:end]
		var sb strings.Builder
		sb.WriteString("INSERT INTO readings(mac, measured, received, temperature, humidity, pressure, provisional) VALUES ")
		args := make([]any, 0, len(chunk)*6)
		for i, r := range chunk {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString("(?,?,?,?,?,?,0)")
			args = append(args, r.mac, r.measured, r.received, r.temp, r.hum, r.pres)
		}
		_, err := tx.Exec(sb.String(), args...)
		check(t, err)
	}
}

func copyBackupSensorReadings(t *testing.T, dst *app, backupPath string, macAliases map[string]string, roles map[string]string) {
	t.Helper()
	ctx := t.Context()
	absPath, err := filepath.Abs(backupPath)
	check(t, err)
	srcURI := url.URL{Scheme: "file", Path: absPath, RawQuery: "mode=ro&immutable=1"}
	srcDB, err := sql.Open("sqlite", srcURI.String())
	check(t, err)
	defer srcDB.Close()

	tx, err := dst.BeginTx(ctx, nil)
	check(t, err)
	defer tx.Rollback()
	q := dst.WithTx(tx)
	for _, alias := range macAliases {
		check(t, q.Register(ctx, alias))
		_, err = tx.Exec("UPDATE sensors SET name = ?, pick = ? WHERE mac = ?", alias, roles[alias], alias)
		check(t, err)
	}

	var batch []readingRow
	for srcMAC, alias := range macAliases {
		rows, err := srcDB.QueryContext(ctx,
			"SELECT measured, received, temperature, humidity, pressure FROM readings WHERE mac = ? ORDER BY measured, id",
			srcMAC,
		)
		check(t, err)
		count := 0
		for rows.Next() {
			var r readingRow
			r.mac = alias
			check(t, rows.Scan(&r.measured, &r.received, &r.temp, &r.hum, &r.pres))
			batch = append(batch, r)
			count++
		}
		check(t, rows.Err())
		check(t, rows.Close())
		if count == 0 {
			t.Fatalf("no readings copied from backup DB for configured %s sensor", roles[alias])
		}
	}
	insertReadingsBatched(t, tx, batch)
	check(t, tx.Commit())
}

type weatherObs struct {
	ts   int64
	temp float64
}

func loadWeatherCSV(t *testing.T, path string) []weatherObs {
	t.Helper()
	raw, err := os.ReadFile(path)
	check(t, err)
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})))
	records, err := r.ReadAll()
	check(t, err)
	if len(records) < 2 {
		t.Fatalf("weather CSV has too few rows: %d", len(records))
	}
	out := make([]weatherObs, 0, len(records)-1)
	for i, rec := range records[1:] {
		if len(rec) < 2 || strings.TrimSpace(rec[0]) == "" || strings.TrimSpace(rec[1]) == "" {
			continue
		}
		ts, err := time.Parse(time.RFC3339, strings.TrimSpace(rec[0]))
		if err != nil {
			t.Fatalf("weather CSV row %d invalid time: %v", i+2, err)
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(rec[1]), 64)
		if err != nil || !isFinite(v) {
			t.Fatalf("weather CSV row %d invalid temp: %v", i+2, err)
		}
		out = append(out, weatherObs{ts: ts.UTC().Unix(), temp: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ts < out[j].ts })
	return out
}

func evaluateHistory(t *testing.T, label string, hours []hourlyJoin, opts fitOptions) {
	t.Helper()
	fit, err := fitFromHourly(hours, opts)
	check(t, err)
	if !fit.OK {
		t.Fatal(fit.Message)
	}
	var days []dailySample
	var actual, explained, forecast []float64
	for _, pt := range fit.DailyPoints {
		if len(days) > 0 && days[len(days)-1].Date[:7] == pt.Date[:7] {
			continue
		}
		date := time.Unix(pt.Day, 0).UTC()
		month := time.Date(date.Year(), date.Month(), 1, 0, 0, 0, 0, time.UTC)
		start, stop := month.Unix(), month.AddDate(0, 1, 0).Unix()
		train := make([]hourlyJoin, 0, len(hours))
		for _, h := range hours {
			if h.HourStart < start || h.HourStart >= stop {
				train = append(train, h)
			}
		}
		fold, err := fitFromHourly(train, opts)
		check(t, err)
		if !fold.OK {
			t.Fatal(fold.Message)
		}
		input := fold.offsets.apply(hours, opts.StationOnly)
		fo := opts
		m := fold.Candidate
		if !fo.ManualTargets && m.LearnedLow != nil {
			fo.UnoccupiedTempC, fo.OccupiedTempC = *m.LearnedLow, *m.LearnedHigh
		}
		all, _ := aggregateDailySamples(input, fo.UnoccupiedTempC)
		var test []dailySample
		for _, d := range all {
			if d.Day >= start && d.Day < stop {
				test = append(test, d)
				actual = append(actual, d.KWh)
			}
		}
		days = append(days, test...)
		lag := computeLagMap(input, m.LagHours)
		tm := summaryToThermalModel(*m)
		explained = append(explained, predictDailyWithLag(tm, lag, test, fo)...)
		forecast = append(forecast, forecastDays(tm, lag, test, fo)...)
	}
	if len(days) != len(fit.DailyPoints) {
		t.Fatal("incomplete monthly evaluation")
	}
	for i, v := range []string{"explain", "forecast"} {
		var observed []float64
		for _, d := range fit.validationDays {
			observed = append(observed, d.KWh)
		}
		chrono := computeEvalMetrics(fit.validationDays, observed, [][]float64{fit.explaining, fit.forecasting}[i])
		cv := computeEvalMetrics(days, actual, [][]float64{explained, forecast}[i])
		assertUniversalMetrics(t, label, chrono, fit.Candidate)
		assertUniversalMetrics(t, label, cv, nil)
		if label == "sensor-only stays" && v == "forecast" && chrono.CVRMSE > 25 {
			t.Errorf("daily forecast error %.2f%% exceeds 25%%", chrono.CVRMSE)
		}
		t.Logf("RESULT %s %s n=%d start=%s holdout %s %.2f%% monthly %s %.2f%% top5 %.1f%% weeks=%d/%d", label, v, len(days), fit.validationDays[0].Date, formatWeeklyCV(chrono.WeeklyCVRMSE), chrono.CVRMSE, formatWeeklyCV(cv.WeeklyCVRMSE), cv.CVRMSE, chrono.Top5SSEShare, chrono.Weeks, cv.Weeks)
	}
}

func assertDeployedReproducesMetrics(t *testing.T, label string, fitRes modelFitResult, activeRep *modelFitResult, hours []hourlyJoin, opts fitOptions) {
	t.Helper()
	if activeRep == nil || activeRep.Candidate == nil || fitRes.Candidate == nil {
		t.Fatalf("%s: missing candidate or active report", label)
	}
	unoccC, _ := normalizeSetpoints(opts.UnoccupiedTempC, opts.OccupiedTempC)
	days, _ := aggregateDailySamples(hours, unoccC)
	tm := summaryToThermalModel(*fitRes.Candidate)
	rePreds := predictDailyModel(tm, hours, days, opts)
	if len(activeRep.DailyPoints) != len(fitRes.DailyPoints) || len(activeRep.DailyPoints) != len(days) {
		t.Fatalf("%s: daily point count mismatch fit=%d active=%d days=%d", label, len(fitRes.DailyPoints), len(activeRep.DailyPoints), len(days))
	}
	actual := make([]float64, len(days))
	pred := make([]float64, len(days))
	residuals := make([]float64, len(days))
	for i := range days {
		fp, ap := fitRes.DailyPoints[i], activeRep.DailyPoints[i]
		if fp.Day != ap.Day || fp.Holdout != ap.Holdout {
			t.Fatalf("%s: day %d metadata mismatch fit=%+v active=%+v", label, i, fp, ap)
		}
		if math.Abs(fp.PredictedKWh-ap.PredictedKWh) > 1e-6 || math.Abs(ap.PredictedKWh-rePreds[i]) > 1e-6 {
			t.Fatalf("%s: day %d predicted kWh mismatch fit=%.6f active=%.6f direct=%.6f", label, i, fp.PredictedKWh, ap.PredictedKWh, rePreds[i])
		}
		if math.Abs(fp.ActualKWh-ap.ActualKWh) > 1e-6 {
			t.Fatalf("%s: day %d actual kWh mismatch fit=%.6f active=%.6f", label, i, fp.ActualKWh, ap.ActualKWh)
		}
		actual[i] = ap.ActualKWh
		pred[i] = ap.PredictedKWh
		residuals[i] = ap.ActualKWh - ap.PredictedKWh
	}
	gotR2 := r2Slice(actual, pred)
	gotCV := (rmseSlice(actual, pred) / meanSlice(actual)) * 100.0
	gotWeeklyCV, _ := weeklyCVRMSE(days, actual, pred)
	gotSD := sampleStdDev(residuals)
	if fitRes.Candidate.R2 == nil || math.Abs(gotR2-*fitRes.Candidate.R2) > 1e-6 {
		t.Fatalf("%s: deployed R2 %.6f != reported %v", label, gotR2, fitRes.Candidate.R2)
	}
	if fitRes.FullCVRMSE == nil || math.Abs(gotCV-*fitRes.FullCVRMSE) > 1e-6 {
		t.Fatalf("%s: deployed full CV(RMSE) %.6f != reported %v", label, gotCV, fitRes.FullCVRMSE)
	}
	if activeRep.FullCVRMSE == nil || math.Abs(gotCV-*activeRep.FullCVRMSE) > 1e-6 {
		t.Fatalf("%s: activeReport full CV(RMSE) %.6f != deployed %.6f", label, gotCV, *activeRep.FullCVRMSE)
	}
	if gotWeeklyCV != nil {
		if fitRes.FullWeeklyCVRMSE == nil || math.Abs(*gotWeeklyCV-*fitRes.FullWeeklyCVRMSE) > 1e-6 {
			t.Fatalf("%s: deployed full weekly CV(RMSE) %.6f != reported %v", label, *gotWeeklyCV, fitRes.FullWeeklyCVRMSE)
		}
		if activeRep.FullWeeklyCVRMSE == nil || math.Abs(*gotWeeklyCV-*activeRep.FullWeeklyCVRMSE) > 1e-6 {
			t.Fatalf("%s: activeReport full weekly CV(RMSE) %.6f != deployed %.6f", label, *gotWeeklyCV, *activeRep.FullWeeklyCVRMSE)
		}
	}
	if fitRes.Candidate.ResidualSDKWhDay == nil || math.Abs(gotSD-*fitRes.Candidate.ResidualSDKWhDay) > 1e-6 {
		t.Fatalf("%s: deployed residual SD %.6f != reported %v", label, gotSD, fitRes.Candidate.ResidualSDKWhDay)
	}
}

func parseAndVerifyMeterGroup(t *testing.T, paths []string) (ref *parsedMeterFile, refBytes []byte) {
	t.Helper()
	var parsed []*parsedMeterFile
	for i, p := range paths {
		data, err := os.ReadFile(p)
		check(t, err)
		pf, err := parseMeterFile(filepath.Base(p), data)
		check(t, err)
		parsed = append(parsed, pf)
		if i == 0 {
			refBytes = data
		}
	}
	ref = parsed[0]
	var sum float64
	for i, r := range ref.Rows {
		sum += r.KWh
		if i > 0 && r.Start < ref.Rows[i-1].End {
			t.Fatalf("row %d overlaps the previous row: %+v", i, r)
		}
	}
	if math.Abs(sum-ref.TotalKWh) > 1e-6*max(1, sum) {
		t.Fatalf("total %.3f kWh disagrees with row sum %.3f", ref.TotalKWh, sum)
	}
	for f, other := range parsed[1:] {
		if len(other.Rows) != len(ref.Rows) {
			t.Fatalf("meter file %d has %d rows, first file has %d", f+1, len(other.Rows), len(ref.Rows))
		}
		for i := range ref.Rows {
			a, b := ref.Rows[i], other.Rows[i]
			if a.Start != b.Start || a.End != b.End || math.Abs(a.KWh-b.KWh) > 1e-6 {
				t.Fatalf("row %d differs between meter files: %+v vs %+v", i, a, b)
			}
		}
	}
	return ref, refBytes
}

// TestLocalMeterFilesImportAndModelFit validates meter twin parsing, real multi-year
// sensor/station model fitting, setpoint and stay comparisons, chronological
// and blocked monthly cross-validation, and FMI station comparison when configured.
func TestLocalMeterFilesImportAndModelFit(t *testing.T) {
	paths := splitCSVEnv(localEnv(meterFilesEnv))
	if len(paths) == 0 {
		t.Skip(meterFilesEnv + " is not set")
	}
	ref, refBytes := parseAndVerifyMeterGroup(t, paths)
	if ref.Last-ref.First < 35*86400 {
		t.Skipf("model fit needs at least 35 days of meter rows, got %.1f days", float64(ref.Last-ref.First)/86400.0)
	}

	var histRef *parsedMeterFile
	var histBytes []byte
	var histExt string
	if histPaths := splitCSVEnv(localEnv(historyMeterFilesEnv)); len(histPaths) > 0 {
		histRef, histBytes = parseAndVerifyMeterGroup(t, histPaths)
		histExt = filepath.Ext(histPaths[0])
	}

	var latPtr *float64
	if rawLat := strings.TrimSpace(localEnv(latitudeEnv)); rawLat != "" {
		v, err := strconv.ParseFloat(rawLat, 64)
		check(t, err)
		latPtr = &v
	}

	sensorDBPath := strings.TrimSpace(localEnv(sensorDBEnv))
	outdoorMAC := strings.TrimSpace(localEnv(outdoorMACEnv))
	indoorMACs := splitCSVEnv(localEnv(indoorMACsEnv))
	if sensorDBPath == "" || outdoorMAC == "" || len(indoorMACs) == 0 {
		t.Skipf("real sensor settings missing (need %s, %s, %s)", sensorDBEnv, outdoorMACEnv, indoorMACsEnv)
	}

	energyCfgBody := func() string {
		latJSON := "null"
		if latPtr != nil {
			latJSON = strconv.FormatFloat(*latPtr, 'f', 6, 64)
		}
		return fmt.Sprintf(`{"enabled":true,"public_visible":true,"area":"FI","price_source":"elering","forecast_source":"","latitude":%s,"vat_percent":25.5,"margin_c":0.5,"transfer_day_c":4.2,"transfer_night_c":2.1,"tax_c":2.8,"comfort_floor":10,"frost_floor":5,"occupied_temp_c":20,"unoccupied_temp_c":14,"forecast_occupancy":"auto"}`, latJSON)
	}()

	macAliases := map[string]string{outdoorMAC: "OUTDOOR"}
	roles := map[string]string{"OUTDOOR": "outdoor"}
	for i, m := range indoorMACs {
		alias := fmt.Sprintf("INDOOR-%d", i+1)
		macAliases[m] = alias
		roles[alias] = "indoor"
	}

	// Build isolated test app with real sensor readings copied from read-only backup.
	a := isolated(t)
	copyBackupSensorReadings(t, a, sensorDBPath, macAliases, roles)

	c, csrf := signIn(t, a)
	call(t, a, "POST", "/api/admin/energy", energyCfgBody, 200, c, csrf)

	expectedImports := 1
	expectedRows := len(ref.Rows)
	if histRef != nil {
		histName := "history-meter" + histExt
		wHist := uploadMultipart(t, a, "/api/admin/energy/import", histName, histBytes, 200, c, csrf)
		var hCom meterImportResult
		check(t, json.Unmarshal(wHist.Body.Bytes(), &hCom))
		if !hCom.Committed || hCom.Rows != len(histRef.Rows) {
			t.Fatalf("unexpected history commit: %+v", hCom)
		}
		expectedImports++
		expectedRows += len(histRef.Rows)
	}

	name := "meter" + filepath.Ext(paths[0])
	wDry := uploadMultipart(t, a, "/api/admin/energy/import?dry_run=1", name, refBytes, 200, c, csrf)
	var dry meterImportResult
	check(t, json.Unmarshal(wDry.Body.Bytes(), &dry))
	if dry.Format != ref.Format || dry.Rows != len(ref.Rows) || dry.Gaps != ref.Gaps || dry.DuplicateFile {
		t.Fatalf("unexpected dry run: %+v", dry)
	}

	wCommit := uploadMultipart(t, a, "/api/admin/energy/import", name, refBytes, 200, c, csrf)
	var com meterImportResult
	check(t, json.Unmarshal(wCommit.Body.Bytes(), &com))
	if !com.Committed || com.Rows != len(ref.Rows) {
		t.Fatalf("unexpected commit: %+v", com)
	}

	sensorHours, _, _, err := a.joinedMeterHours(t.Context(), "")
	check(t, err)
	if weatherPath := strings.TrimSpace(localEnv(weatherCSVEnv)); weatherPath != "" {
		obs := loadWeatherCSV(t, weatherPath)
		tx, err := a.BeginTx(t.Context(), nil)
		check(t, err)
		q := a.WithTx(tx)
		_, err = tx.Exec("UPDATE energy_config SET resolved_station=1")
		check(t, err)
		for _, ob := range obs {
			_, err = q.SaveObservation(t.Context(), db.SaveObservationParams{Station: 1, Start: ob.ts - 3600, Temperature: ob.temp})
			check(t, err)
		}
		check(t, tx.Commit())
	}
	// Fit model via HTTP endpoint (must NOT activate automatically).
	wFit := call(t, a, "POST", "/api/admin/energy/fit", "{}", 200, c, csrf)
	var fitRes modelFitResult
	check(t, json.Unmarshal(wFit.Body.Bytes(), &fitRes))
	if !fitRes.OK || fitRes.Candidate == nil || fitRes.Candidate.Active {
		t.Fatalf("expected inactive fitted candidate: %+v", fitRes)
	}
	if fitRes.HoldoutR2 == nil || fitRes.HoldoutRMSE == nil || fitRes.Candidate.CVRMSE == nil {
		t.Fatalf("missing holdout metrics from API fit: %+v", fitRes)
	}
	if fitRes.PeriodStats == nil {
		t.Fatalf("expected periodStats: %+v", fitRes.PeriodStats)
	}

	// Activate candidate explicitly via POST /api/admin/energy/activate.
	call(t, a, "POST", "/api/admin/energy/activate", fmt.Sprintf(`{"id":%d}`, fitRes.Candidate.ID), 200, c, csrf)

	wAdmEnergy := call(t, a, "GET", "/api/admin/energy", "", 200, c, "")
	var admEnergy adminEnergyResponse
	check(t, json.Unmarshal(wAdmEnergy.Body.Bytes(), &admEnergy))
	if admEnergy.ActiveReport == nil || admEnergy.ActiveReport.Candidate == nil || admEnergy.ActiveReport.Candidate.ID != fitRes.Candidate.ID {
		t.Fatalf("expected activated model in adminEnergy: %+v", admEnergy.ActiveReport)
	}
	if len(admEnergy.Imports) != expectedImports || admEnergy.MeterStats.Count == 0 || admEnergy.MeterStats.Count > int64(expectedRows) {
		t.Fatalf("unexpected imports/stats: imports=%d count=%d max=%d", len(admEnergy.Imports), admEnergy.MeterStats.Count, expectedRows)
	}

	cfg, err := a.EnergyConfig(t.Context(), "")
	check(t, err)
	hours, _, _, err := a.joinedMeterHours(t.Context(), "")
	check(t, err)
	if histRef != nil && cfg.ResolvedStation.Valid && len(hours) <= len(sensorHours) {
		t.Fatal("station history did not extend API fit")
	}
	cand := fitRes.Candidate
	if cand.ForecastDaily == nil {
		t.Fatal("missing forecasting error")
	}
	if !isFinite(*cand.ForecastDaily) || *cand.ForecastDaily < 0 || (cand.ForecastWeekly != nil && !isFinite(*cand.ForecastWeekly)) {
		t.Fatal("invalid forecasting error")
	}
	if *cand.ForecastDaily > 25 {
		t.Logf("daily forecasting target missed (%.2f%%)", *cand.ForecastDaily)
	}
	t.Logf("API n=%d explaining=%s/%.2f%% forecasting=%s/%.2f%% %s", len(fitRes.DailyPoints), formatWeeklyCV(cand.WeeklyCVRMSE), *cand.CVRMSE, formatWeeklyCV(cand.ForecastWeekly), *cand.ForecastDaily, formatModelParams(*cand))
	if cand.LearnedLow != nil && cand.DailyBandPct != nil && cand.WeeklyBandPct != nil {
		t.Logf("learned %.1f/%.1f °C, bands ±%.1f%%/%.1f%%", *cand.LearnedLow, *cand.LearnedHigh, *cand.DailyBandPct, *cand.WeeklyBandPct)
	}
	if tc := fitRes.TauCheck; tc != nil && tc.EmpiricalTauHours != nil {
		t.Logf("balance %.2f h episodes %d warning=%q", *tc.EmpiricalTauHours, tc.Episodes, tc.Warning)
	}
	if fitRes.PeriodStats.WeightedSpotC != nil {
		t.Logf("weighted spot %.3f", *fitRes.PeriodStats.WeightedSpotC)
	}
	apiOpts := fitOptionsFromConfig(effectiveTargets(cfg, summaryToThermalModel(*cand)))
	if cand.LearnedLow != nil {
		apiOpts.UnoccupiedTempC, apiOpts.OccupiedTempC = *cand.LearnedLow, *cand.LearnedHigh
	}
	rawDays, _ := aggregateDailySamples(hours, apiOpts.UnoccupiedTempC)
	calibrated := calibrateStation(rawDays).apply(hours, false)
	assertDeployedReproducesMetrics(t, "API", fitRes, admEnergy.ActiveReport, calibrated, apiOpts)
	todayStart, _ := helsinkiDayBounds(time.Unix(ref.Last, 0))
	today := time.Unix(todayStart, 0).In(helsinkiLoc)
	active, err := a.ActiveEnergyModel(t.Context(), "")
	check(t, err)
	model := fromDBModel(active)
	cfg = effectiveTargets(cfg, model)
	temps, err := a.stationTemperatures(t.Context(), cfg, 0, todayStart)
	check(t, err)
	offsets := calibrateStation(rawDays)
	for ts, v := range temps {
		*v += offsets[localHour(ts)]
	}
	out, in, err := a.roleMACs(t.Context(), "")
	check(t, err)
	cfg.MarginC, cfg.TaxC, cfg.TransferDayC, cfg.TransferNightC = 0, 0, 0, sql.NullFloat64{}
	tips, _, err := a.energyHistory(t.Context(), cfg, model, nil, today, out, in, temps)
	check(t, err)
	if tips.YearPrice != nil && tips.AwayKWh != nil {
		t.Logf("TIPS end=%s %d days %.4f c timing=€%+.2f/yr 3kWh=%.4f 15kWh=%.4f away=%.2f home=%.2f", today.Format(time.DateOnly), tips.Days, *tips.YearPrice, tips.TimingEuro, tips.SaunaEuro, tips.PreheatEuro, *tips.AwayKWh, *tips.HomeKWh)
	}
	cfg, err = a.EnergyConfig(t.Context(), "")
	check(t, err)
	var station []hourlyJoin
	for _, h := range hours {
		if h.Station != nil {
			station = append(station, h)
		}
	}
	for _, source := range []string{"sensor", "sensor-only", "station", "calibrated"} {
		input := hours
		if source == "sensor-only" {
			input = sensorHours
		} else if source != "sensor" {
			input = station
		}
		if len(input) == 0 {
			continue
		}
		for _, variant := range []string{"current", "learned", "stays"} {
			t.Run(source+"-"+variant, func(t *testing.T) {
				t.Parallel()
				opts := fitOptionsFromConfig(cfg)
				opts.ManualTargets = variant == "current"
				opts.NoStays = variant != "stays"
				opts.StationOnly = source == "station" || source == "calibrated"
				opts.RawStation = source == "station"
				evaluateHistory(t, source+" "+variant, input, opts)
			})
		}
	}

}

func TestBurnRateMeasuredTrailingAndClockChange(t *testing.T) {
	a := isolated(t)
	post(t, a, `{"data":{"gw_mac":"GW","tags":{}}}`, 200)
	c, csrf := signIn(t, a)
	call(t, a, "POST", "/api/admin/energy", `{"enabled":true,"public_visible":true,"area":"FI","price_source":"elering","forecast_source":"","vat_percent":25.5,"margin_c":0,"transfer_day_c":0,"tax_c":0,"comfort_floor":10,"frost_floor":5}`, 200, c, csrf)

	// Target spring-forward clock-change day 2026-03-29 (92 quarters = 23 hours in Helsinki).
	dayStart, dayEnd := helsinkiDayBounds(time.Date(2026, 3, 29, 12, 0, 0, 0, helsinkiLoc))
	now := dayStart + 12*3600
	a.nowFn = func() time.Time { return time.Unix(now, 0) }

	tx, err := a.BeginTx(t.Context(), nil)
	check(t, err)
	q := a.WithTx(tx)
	check(t, q.Register(t.Context(), "OUT"))
	check(t, q.Register(t.Context(), "IN"))
	_, err = tx.Exec("UPDATE sensors SET gateway='GW', name='Outdoor', pick='outdoor' WHERE mac='OUT'")
	check(t, err)
	_, err = tx.Exec("UPDATE sensors SET gateway='GW', name='Indoor', pick='indoor' WHERE mac='IN'")
	check(t, err)

	// 20 trailing days at 0 °C outdoor (15 °C indoor) and 100 EUR/MWh spot,
	// vs today at -15 °C outdoor (2x colder ΔT!) and 200 EUR/MWh spot (2x pricier!).
	rStmt, err := tx.Prepare("INSERT INTO readings(mac, stamp, measured, received, temperature, humidity, pressure, provisional) VALUES(?,?,?,?,?,50,101.3,0)")
	check(t, err)
	pStmt, err := tx.Prepare(`INSERT INTO spot_prices(area, start, "end", eur_mwh, source, fetched) VALUES('FI',?,?,?,'elering',?)`)
	check(t, err)
	for ts := dayStart - 20*86400; ts < dayEnd; ts += 3600 {
		tOut := 0.0
		eur := 100.0
		if ts >= dayStart {
			tOut = -15.0
			eur = 200.0
		}
		if ts <= now {
			_, err = rStmt.Exec("OUT", ts, ts, ts, tOut)
			check(t, err)
			_, err = rStmt.Exec("IN", ts, ts, ts, 15.0)
			check(t, err)
		}
		_, err = pStmt.Exec(ts, ts+3600, eur, now)
		check(t, err)
	}
	check(t, rStmt.Close())
	check(t, pStmt.Close())
	check(t, tx.Commit())

	w := call(t, a, "GET", "/api/energy", "", 200, nil, "")
	var snap energySnapshot
	check(t, json.Unmarshal(w.Body.Bytes(), &snap))
	if snap.Burn == nil || snap.Burn.TotalQuarters != 92 || snap.Burn.Measured {
		t.Fatalf("expected 92 quarters unmeasured on March 29: %+v", snap.Burn)
	}
	if snap.Burn.Comparison == nil || snap.Burn.Comparison.TrailingDays != 20 {
		t.Fatalf("expected 20-day trailing comparison: %+v", snap.Burn.Comparison)
	}
	// Weather factor ~ 1.8x (because base 0.35 + UA*30 vs base 0.35 + UA*15 on 23h vs 24h), price factor ~ 2.0x!
	if snap.Burn.Comparison.PriceFactor < 1.9 || snap.Burn.Comparison.PriceFactor > 2.1 {
		t.Fatalf("expected ~2.0x price factor, got %.3f", snap.Burn.Comparison.PriceFactor)
	}
	if snap.Burn.Comparison.WeatherFactor < 1.5 || snap.Burn.Comparison.WeatherFactor > 2.1 {
		t.Fatalf("expected ~1.8x weather factor, got %.3f", snap.Burn.Comparison.WeatherFactor)
	}
	if math.Abs(snap.Burn.Comparison.TotalFactor-snap.Burn.Comparison.WeatherFactor*snap.Burn.Comparison.PriceFactor) > 1e-6 {
		t.Fatalf("total factor must equal weather * price: %+v", snap.Burn.Comparison)
	}

	// Now cover today completely with meter_readings -> burn.Measured must flip to true!
	impID, err := a.InsertMeterImport(t.Context(), db.InsertMeterImportParams{Gateway: "GW",
		Sha256: []byte("today-meter"), Filename: "today.csv", Imported: now, Rows: 23, First: dayStart, Last: dayEnd,
	})
	check(t, err)
	for ts := dayStart; ts < dayEnd; ts += 3600 {
		check(t, a.UpsertMeterReading(t.Context(), db.UpsertMeterReadingParams{Gateway: "GW",
			Start: ts, End: ts + 3600, Kwh: 4.0, ImportID: impID,
		}))
	}
	w2 := call(t, a, "GET", "/api/energy", "", 200, nil, "")
	var snap2 energySnapshot
	check(t, json.Unmarshal(w2.Body.Bytes(), &snap2))
	if !snap2.Burn.Measured || snap2.Burn.TodayKWh == nil || math.Abs(*snap2.Burn.TodayKWh-92.0) > 1e-6 {
		t.Fatalf("expected measured 92.0 kWh today: %+v", snap2.Burn)
	}
}

func TestMeterMixedResolutionKeepsEachRowsLength(t *testing.T) {
	file := "Alkuaika;Määrä (kWh)\n" +
		"2025-09-30T20:00:00Z;4,0\n" +
		"2025-09-30T21:00:00Z;4,0\n" +
		"2025-09-30T22:00:00Z;1,0\n" +
		"2025-09-30T22:15:00Z;1,0\n" +
		"2025-09-30T22:30:00Z;1,0\n" +
		"2025-09-30T22:45:00Z;1,0\n"
	parsed, err := parseMeterFile("datahub.csv", []byte(file))
	check(t, err)
	want := []int64{3600, 3600, 900, 900, 900, 900}
	for i, r := range parsed.Rows {
		if r.End-r.Start != want[i] {
			t.Fatalf("row %d: length %d, want %d", i, r.End-r.Start, want[i])
		}
	}
	if parsed.Gaps != 0 {
		t.Fatalf("contiguous mixed-resolution file reported %d gaps", parsed.Gaps)
	}
}

func buildXLSX(t *testing.T, sheet, styles string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string]string{"xl/worksheets/sheet1.xml": sheet, "xl/styles.xml": styles} {
		w, err := zw.Create(name)
		check(t, err)
		_, err = io.WriteString(w, body)
		check(t, err)
	}
	check(t, zw.Close())
	return buf.Bytes()
}

func TestMeterXLSXReadsExcelDateSerials(t *testing.T) {
	serial := func(local time.Time) string {
		wall := time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), local.Minute(), 0, 0, time.UTC)
		return strconv.FormatFloat(wall.Sub(excelEpoch).Hours()/24, 'f', 10, 64)
	}
	first := time.Date(2026, 1, 10, 0, 0, 0, 0, helsinkiLoc)
	second := first.Add(time.Hour)
	styles := `<styleSheet><numFmts><numFmt numFmtId="164" formatCode="d.m.yyyy\ h:mm"/><numFmt numFmtId="165" formatCode="0.00\ &quot;kWh&quot;"/></numFmts>` +
		`<cellXfs><xf numFmtId="0"/><xf numFmtId="22"/><xf numFmtId="164"/><xf numFmtId="165"/></cellXfs></styleSheet>`
	sheet := `<worksheet><sheetData>` +
		`<row r="1"><c r="A1" t="inlineStr"><is><t>start</t></is></c><c r="B1" t="inlineStr"><is><t>consumption</t></is></c></row>` +
		`<row r="2"><c r="A2" s="1"><v>` + serial(first) + `</v></c><c r="B2" s="3"><v>1.5</v></c></row>` +
		`<row r="3"><c r="A3" s="2"><v>` + serial(second) + `</v></c><c r="B3"><v>2.25</v></c></row>` +
		`</sheetData></worksheet>`
	parsed, err := parseMeterFile("meter.xlsx", buildXLSX(t, sheet, styles))
	check(t, err)
	if len(parsed.Rows) != 2 || parsed.Rows[0].Start != first.Unix() || parsed.Rows[1].Start != second.Unix() {
		t.Fatalf("unexpected rows: %+v", parsed.Rows)
	}
	if parsed.Rows[0].KWh != 1.5 || parsed.Rows[1].KWh != 2.25 {
		t.Fatalf("kWh cells must stay numbers: %+v", parsed.Rows)
	}
}

func TestMeterXLSXRejectsColumnsBeyondExcel(t *testing.T) {
	sheet := `<worksheet><sheetData><row r="1"><c r="ZZZZZZZ1" t="inlineStr"><is><t>x</t></is></c></row></sheetData></worksheet>`
	if _, err := parseMeterFile("bomb.xlsx", buildXLSX(t, sheet, "")); err == nil {
		t.Fatal("expected out-of-range column reference to be rejected")
	}
}

func TestTimingCountsOnlyHeatingAndPreheatsCloseToThePeak(t *testing.T) {
	baseTS := time.Date(2026, 1, 15, 0, 0, 0, 0, helsinkiLoc).Unix()
	cfg := db.EnergyConfig{Area: "FI", VatPercent: 25.5, ComfortFloor: 10, FrostFloor: 5}
	var prices []db.SpotPrice
	for i := range 96 {
		st := baseTS + int64(i)*900
		eur := 90.0
		switch {
		case i >= 4 && i < 16:
			eur = 10
		case i >= 56 && i < 68:
			eur = 30
		case i >= 68 && i < 80:
			eur = 260
		}
		prices = append(prices, db.SpotPrice{Area: "FI", Start: st, End: st + 900, EurMwh: eur, Source: "elering"})
	}
	peakStart, peakEnd := baseTS+68*900, baseTS+80*900

	baseOnly := thermalModel{BaseKW: 0.4, OccKW: 0.5}
	_, adv := buildTiming(timingInput{
		Now: baseTS, Config: cfg, Model: baseOnly, Prices: prices,
		SensorsReady: true, OutdoorTempNow: -10, OutdoorLagNow: -10, IndoorTempNow: 20,
		ForecastOccupied: 1.0,
	})
	if len(adv.Peaks) != 1 || adv.Peaks[0].EstKWh != 0 || adv.Peaks[0].AtStakeEur != 0 {
		t.Fatalf("base and occupancy loads must not count as shiftable heating: %+v", adv.Peaks)
	}

	capC := 6.0
	tau := 30.0
	model := thermalModel{BaseKW: 0.4, UAKWPerK: 0.2, CapacityKWhPerK: &capC}
	cfg.MaxHeatKw = sql.NullFloat64{Float64: 15, Valid: true}
	_, adv = buildTiming(timingInput{
		Now: baseTS, Config: cfg, Model: model, Prices: prices,
		SensorsReady: true, OutdoorTempNow: -10, OutdoorLagNow: -10, IndoorTempNow: 11,
		TauCheck: &tauCheck{Episodes: 3, EmpiricalTauHours: &tau},
	})
	if len(adv.Peaks) != 1 || adv.Peaks[0].Coast == nil || adv.Peaks[0].Coast.Mode != "preheat" {
		t.Fatalf("expected preheat advice: %+v", adv.Peaks)
	}
	coast := adv.Peaks[0].Coast
	coastHours := float64(peakEnd-*coast.PreheatEnd) / 3600
	if *coast.PreheatEnd != peakStart {
		t.Fatal("preheat must use a feasible cheap window")
	}
	recoveryC := 90.0 / 10 * 1.255
	skipped := adv.Peaks[0].EstKWh * adv.Peaks[0].AvgC / 100
	preheat := *coast.PreheatKWh * *coast.PreheatAvgC / 100
	buyBackAll := skipped - preheat - capC*(11-*coast.EndIndoorC)*recoveryC/100
	if *coast.SavingEur <= buyBackAll || *coast.SavingEur >= skipped-preheat {
		t.Fatalf("saving %.3f must beat buying all the heat back (%.3f) without exceeding the skipped heat (%.3f)",
			*coast.SavingEur, buyBackAll, skipped-preheat)
	}
	if *coast.PreheatKWh < capC**coast.PreheatDeltaC {
		t.Fatalf("pre-heat %.2f kWh is less than the %.2f kWh stored", *coast.PreheatKWh, capC**coast.PreheatDeltaC)
	}
	if *coast.PreheatEnd > peakStart || coastIndoorTemp(11+*coast.PreheatDeltaC, -10, coastHours, tau) < cfg.ComfortFloor {
		t.Fatalf("pre-heat at %s–%s +%.1f °C cannot carry the building through the 17:00 peak",
			helsinkiHHMM(*coast.PreheatStart), helsinkiHHMM(*coast.PreheatEnd), *coast.PreheatDeltaC)
	}
}

func TestUnifiedPredictionSolarAndForecastOccupancy(t *testing.T) {
	a := isolated(t)
	post(t, a, `{"data":{"gw_mac":"GW","tags":{}}}`, 200)
	now := time.Date(2026, 4, 15, 12, 0, 0, 0, helsinkiLoc).Unix()
	a.nowFn = func() time.Time { return time.Unix(now, 0) }
	c, csrf := signIn(t, a)

	// Invalid occupancy settings must be rejected.
	call(t, a, "POST", "/api/admin/energy", `{"enabled":true,"public_visible":true,"area":"FI","price_source":"elering","forecast_source":"","vat_percent":25.5,"margin_c":0,"transfer_day_c":0,"tax_c":0,"comfort_floor":10,"frost_floor":5,"manual_targets":true,"occupied_temp_c":14,"unoccupied_temp_c":20,"forecast_occupancy":"auto"}`, 400, c, csrf)
	call(t, a, "POST", "/api/admin/energy", `{"enabled":true,"public_visible":true,"area":"FI","price_source":"elering","forecast_source":"","vat_percent":25.5,"margin_c":0,"transfer_day_c":0,"tax_c":0,"comfort_floor":10,"frost_floor":5,"occupied_temp_c":20,"unoccupied_temp_c":14,"forecast_occupancy":"maybe"}`, 400, c, csrf)

	// Seed outdoor (-5 °C) and indoor (14 °C = standby) sensors and prices.
	tx, err := a.BeginTx(t.Context(), nil)
	check(t, err)
	q := a.WithTx(tx)
	check(t, q.Register(t.Context(), "OUT"))
	check(t, q.Register(t.Context(), "IN"))
	_, err = tx.Exec("UPDATE sensors SET gateway='GW', name='Out', pick='outdoor' WHERE mac='OUT'")
	check(t, err)
	_, err = tx.Exec("UPDATE sensors SET gateway='GW', name='In', pick='indoor' WHERE mac='IN'")
	check(t, err)
	dayStart, dayEnd := helsinkiDayBounds(time.Unix(now, 0))
	for ts := dayStart - 86400; ts <= now; ts += 900 {
		_, err = tx.Exec("INSERT INTO readings(mac, stamp, measured, received, temperature, humidity, pressure, provisional) VALUES('OUT',?,?,?,-5.0,60,101.3,0)", ts, ts, ts)
		check(t, err)
		_, err = tx.Exec("INSERT INTO readings(mac, stamp, measured, received, temperature, humidity, pressure, provisional) VALUES('IN',?,?,?,14.0,45,101.3,0)", ts, ts, ts)
		check(t, err)
	}
	for ts := dayStart; ts < dayEnd+24*3600; ts += 900 {
		_, err = tx.Exec(`INSERT INTO spot_prices(area, start, "end", eur_mwh, source, fetched) VALUES('FI',?,?,100,'elering',?)`, ts, ts+900, now)
		check(t, err)
	}
	check(t, tx.Commit())

	// Activate a fitted model with solar gain and occupancy load.
	lat := 65.0
	mID, err := a.InsertEnergyModel(t.Context(), db.InsertEnergyModelParams{Gateway: "GW",
		Created:            now,
		Kind:               "fit",
		BaseKw:             0.40,
		UaKwPerK:           0.20,
		LagHours:           0,
		SolarGainKwPerKwm2: 1.50,
		OccKw:              0.50,
		DailyBandPct:       sql.NullFloat64{Float64: 20, Valid: true},
		WeeklyBandPct:      sql.NullFloat64{Float64: 10, Valid: true},
		Active:             false,
	})
	check(t, err)
	call(t, a, "POST", "/api/admin/energy/activate", fmt.Sprintf(`{"id":%d}`, mID), 200, c, csrf)

	// 1. Auto mode with indoor=14 °C -> unoccupied (sensor), solar reduces power below no-solar.
	call(t, a, "POST", "/api/admin/energy", `{"enabled":true,"public_visible":true,"area":"FI","price_source":"elering","forecast_source":"fmi","latitude":65,"longitude":25,"vat_percent":25.5,"margin_c":0,"transfer_day_c":0,"tax_c":0,"comfort_floor":10,"frost_floor":5,"occupied_temp_c":20,"unoccupied_temp_c":14,"forecast_occupancy":"auto"}`, 200, c, csrf)
	for ts := dayStart; ts < dayEnd+8*86400; ts += 3600 {
		check(t, a.InsertForecast(t.Context(), db.InsertForecastParams{Gateway: "GW", Start: ts, Temperature: -5, Issued: now, Source: "test"}))
	}
	var snapAuto energySnapshot
	check(t, json.Unmarshal(call(t, a, "GET", "/api/energy", "", 200, nil, "").Body.Bytes(), &snapAuto))
	if snapAuto.Burn.OccupancyMode != "unoccupied" || snapAuto.Burn.OccupancySource != "sensor" {
		t.Fatalf("expected unoccupied(sensor) in auto mode: %+v", snapAuto.Burn)
	}
	tm := summaryToThermalModel(*snapAuto.Model)
	wantNow, _ := tm.predictPower(powerInput{Timestamp: now, Tin: 14.0, ToutLag: -5.0, Latitude: &lat, Occupied: 0})
	if math.Abs(*snapAuto.Burn.NowKW-wantNow) > 1e-6 {
		t.Fatalf("NowKW %.6f != predictPower %.6f", *snapAuto.Burn.NowKW, wantNow)
	}
	if len(snapAuto.Prices) == 0 || snapAuto.Prices[0].EstKW == nil || math.Abs(*snapAuto.Prices[0].EstKW-wantNow) > 1e-6 {
		t.Fatalf("timing slot EstKW mismatch with predictPower: got %v want %.6f", snapAuto.Prices[0].EstKW, wantNow)
	}

	// The setting decides occupancy; the fresh reading still sets today's indoor temperature.
	call(t, a, "POST", "/api/admin/energy", `{"enabled":true,"public_visible":true,"area":"FI","price_source":"elering","forecast_source":"fmi","latitude":65,"longitude":25,"vat_percent":25.5,"margin_c":0,"transfer_day_c":0,"tax_c":0,"comfort_floor":10,"frost_floor":5,"occupied_temp_c":20,"unoccupied_temp_c":14,"forecast_occupancy":"occupied"}`, 200, c, csrf)
	var snapOcc energySnapshot
	check(t, json.Unmarshal(call(t, a, "GET", "/api/energy", "", 200, c, "").Body.Bytes(), &snapOcc))
	if snapOcc.Burn.OccupancySource != "manual" || snapOcc.Burn.OccupancyMode != "occupied" || *snapOcc.Burn.TodayKWh <= *snapAuto.Burn.TodayKWh {
		t.Fatalf("always occupied must hold today despite a cool indoor reading: %+v", snapOcc.Burn)
	}
	if snapOcc.Outlook == nil || len(snapOcc.Outlook.Days) != 7 || snapOcc.Outlook.Days[1].KWh == nil || *snapOcc.Outlook.Days[1].KWh <= *snapAuto.Outlook.Days[1].KWh {
		t.Fatal("future days must follow the plan")
	}

	var public energySnapshot
	check(t, json.Unmarshal(call(t, a, "GET", "/api/energy", "", 200, nil, "").Body.Bytes(), &public))
	if public.Burn.OccupancySource != "sensor" || *public.Burn.TodayKWh != *snapAuto.Burn.TodayKWh || *public.Outlook.Days[1].KWh != *snapAuto.Outlook.Days[1].KWh {
		t.Fatalf("signed-out visitors must not see the occupancy plan: %+v", public.Burn)
	}
	if public.Tips == nil || public.Tips.AwayKWh != nil || public.Tips.HomeKWh != nil || public.Tips.YearPrice != nil {
		t.Fatalf("signed-out visitors must not get yearly meter splits: %+v", public.Tips)
	}
}

func TestMeterSpotColumnBeforeConsumption(t *testing.T) {
	file := "Alkuaika;Spot (c/kWh);Kulutus (kWh)\n5.1.2026 0:00;12,5;3,2\n5.1.2026 1:00;8,0;2,9\n"
	parsed, err := parseMeterFile("spot-first.csv", []byte(file))
	check(t, err)
	if math.Abs(parsed.TotalKWh-6.1) > 1e-9 || parsed.Rows[0].SpotC == nil || *parsed.Rows[0].SpotC != 12.5 {
		t.Fatalf("spot price read as consumption: %+v", parsed.Rows)
	}
}

func TestMeterRejectsImplausibleRows(t *testing.T) {
	for name, file := range map[string]string{
		"unbounded kWh":      "Alkuaika;Kulutus (kWh)\n5.1.2026 0:00;1e308\n5.1.2026 1:00;1e308\n",
		"off-quarter start":  "Alkuaika;Kulutus (kWh)\n5.1.2026 0:10;1\n5.1.2026 1:10;1\n",
		"explicit 2h end":    "Alkuaika;Loppuaika;Kulutus (kWh)\n5.1.2026 0:00;5.1.2026 2:00;1\n",
		"hour and quarter":   "Alkuaika;Loppuaika;Kulutus (kWh)\n5.1.2026 0:00;5.1.2026 1:00;4\n5.1.2026 0:15;5.1.2026 0:30;1\n",
		"spot out of market": "Alkuaika;Spot (c/kWh);Kulutus (kWh)\n5.1.2026 0:00;5000;1\n",
	} {
		if _, err := parseMeterFile("bad.csv", []byte(file)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestMeterImportRejectsOverlapWithStoredReadings(t *testing.T) {
	a := isolated(t)
	c, csrf := signIn(t, a)
	quarters := "Alkuaika;Kulutus (kWh)\n5.1.2026 0:00;1\n5.1.2026 0:15;1\n5.1.2026 0:30;1\n5.1.2026 0:45;1\n"
	uploadMultipart(t, a, "/api/admin/energy/import", "q.csv", []byte(quarters), 200, c, csrf)
	hourly := "Alkuaika;Loppuaika;Kulutus (kWh)\n5.1.2026 0:00;5.1.2026 1:00;4\n"
	uploadMultipart(t, a, "/api/admin/energy/import?dry_run=1", "h.csv", []byte(hourly), 400, c, csrf)
	uploadMultipart(t, a, "/api/admin/energy/import", "h.csv", []byte(hourly), 400, c, csrf)
	stats, err := a.MeterReadingsStats(t.Context(), "")
	check(t, err)
	if stats.Count != 4 || stats.TotalKwh != 4 {
		t.Fatalf("stored readings changed: %+v", stats)
	}
	same := "Alkuaika;Kulutus (kWh)\n5.1.2026 0:30;2\n5.1.2026 0:45;2\n"
	w := uploadMultipart(t, a, "/api/admin/energy/import", "same.csv", []byte(same), 200, c, csrf)
	var res meterImportResult
	check(t, json.Unmarshal(w.Body.Bytes(), &res))
	if res.Overlaps != 2 {
		t.Fatalf("same-interval replacement counted %d overlaps, want 2", res.Overlaps)
	}
}

func TestMeterMergeBlamesOnlyTheNewFile(t *testing.T) {
	legacy := []db.MeterReading{{Start: 0, End: 3600}, {Start: 900, End: 1800}}
	if _, c := mergeMeterRanges(legacy, []parsedMeterRow{{Start: 7200, End: 8100}}); c != nil {
		t.Fatalf("a stored overlap blocked an unrelated import: %v", c)
	}
	if _, c := mergeMeterRanges(legacy, []parsedMeterRow{{Start: 1800, End: 2700}}); c == nil || c[0] != 1800 || c[1] != 0 {
		t.Fatalf("missed a new row inside an earlier stored hour: %v", c)
	}
}

func TestCoastSavingCountsHeatNeverBoughtBack(t *testing.T) {
	const ua, capC, tOut, hold, floor, priceC = 0.2, 6.0, -10.0, 20.0, 10.0, 100.0
	tau := capC / ua
	holdKWh := ua * (hold - tOut) * 0.25
	slots := make([]energyPriceSlot, 64)
	heat := make([]slotHeat, len(slots))
	for i := range slots {
		slots[i] = energyPriceSlot{Start: int64(i) * 900, End: int64(i+1) * 900, AllInC: priceC}
		heat[i] = slotHeat{kwh: holdKWh, holdC: hold}
	}
	in := timingInput{Model: thermalModel{UAKWPerK: ua, CapacityKWhPerK: floatPtr(capC)}}
	const coastEnd = 15

	skipped, end := coastSkippedEur(slots[:coastEnd+1], heat[:coastEnd+1], hold, tOut, tau, floor, ua)
	if want := coastIndoorTemp(hold, tOut, 4, tau); math.Abs(end-want) > 1e-9 {
		t.Fatalf("4 h coast ends at %.3f °C, want %.3f", end, want)
	}
	hours := float64(coastEnd+1) / 4
	lowerLossKWh := ua*(hold-tOut)*(hours-tau*(1-math.Exp(-hours/tau))) + ua*(hold-end)*0.25
	net := (skipped - reheatEur(slots, heat, coastEnd, end, in, priceC)) / priceC * 100
	if math.Abs(net-lowerLossKWh)/lowerLossKWh > 0.01 {
		t.Fatalf("net saving %.2f kWh, want the %.2f kWh the cooler building did not lose", net, lowerLossKWh)
	}

	in.Config.MaxHeatKw = sql.NullFloat64{Float64: holdKWh/0.25 + 0.5, Valid: true}
	for i := coastEnd + 1; i < len(slots); i++ {
		slots[i].AllInC = priceC + float64(i-coastEnd)*10
	}
	uncapped := reheatEur(slots, heat, coastEnd, end, timingInput{Model: in.Model}, priceC)
	capped := reheatEur(slots, heat, coastEnd, end, in, priceC)
	if capped <= uncapped {
		t.Fatalf("a small heater reheats into rising prices: %.3f € should exceed %.3f €", capped, uncapped)
	}
	if owed := reheatEur(slots[:coastEnd+3], heat[:coastEnd+3], coastEnd, end, in, 1000); owed <= capped {
		t.Fatalf("heat still owed at the horizon end must be priced: %.3f € vs %.3f €", owed, capped)
	}

	for i := range slots {
		slots[i].AllInC = priceC
	}
	floorSkipped, floored := coastSkippedEur(slots[:48], heat[:48], hold, tOut, tau, 18, ua)
	floorHoldKWh := ua * (18 - tOut) * 0.25
	if floored != 18 || floorSkipped >= 48*(holdKWh-floorHoldKWh/2)*priceC/100 {
		t.Fatalf("a 12 h coast must hold the 18 °C floor and buy heat for it: %.2f °C, %.2f €", floored, floorSkipped)
	}
}
