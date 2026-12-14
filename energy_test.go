// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

	req := httptest.NewRequest(http.MethodPost, path, &buf)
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
	activeModel, err := a.ActiveEnergyModel(t.Context())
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
			fmiCalls++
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
		snap := call(t, a, "GET", "/api/energy", "", 200, nil, "")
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
	if psCalls != 1 || fmiCalls != 1 {
		t.Fatalf("expected fallback ps=1 and fmi=1, got ps=%d fmi=%d", psCalls, fmiCalls)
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
	fc2, err := b.ForecastIssued(t.Context())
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

	// Enable energy & insert prices from fixture.
	call(t, a, "POST", "/api/admin/energy", `{"enabled":true,"public_visible":true,"area":"FI","price_source":"elering","forecast_source":"","vat_percent":25.5,"margin_c":0.5,"transfer_day_c":4.0,"tax_c":2.8,"comfort_floor":10,"frost_floor":5}`, 200, c, csrf)
	elRaw, err := os.ReadFile("testdata/elering.json")
	check(t, err)
	elRows, err := parseEleringPrices(elRaw, "FI", now)
	check(t, err)
	check(t, a.saveSpotPricesTx(t.Context(), elRows))

	// Load current admin settings to edit sensor roles.
	admRes := call(t, a, "GET", "/api/admin", "", 200, c, "")
	var adm struct{ Settings settings }
	check(t, json.Unmarshal(admRes.Body.Bytes(), &adm))

	// Reject >1 outdoor sensor atomically.
	badCfg := adm.Settings
	badCfg.Sensors[0].Role = optField[string]{Set: true, Valid: true, Value: "outdoor"}
	badCfg.Sensors[1].Role = optField[string]{Set: true, Valid: true, Value: "outdoor"}
	rawBad, _ := json.Marshal(badCfg)
	call(t, a, "POST", "/api/admin/settings", string(rawBad), 400, c, csrf)

	// Assign OUT1=outdoor (hidden!), IN1=indoor, IN2=indoor.
	goodCfg := adm.Settings
	for i := range goodCfg.Sensors {
		switch goodCfg.Sensors[i].Mac {
		case "OUT1":
			goodCfg.Sensors[i].Name = "SecretYard"
			goodCfg.Sensors[i].Role = optField[string]{Set: true, Valid: true, Value: "outdoor"}
			goodCfg.Sensors[i].Hidden = true
		case "IN1", "IN2":
			goodCfg.Sensors[i].Role = optField[string]{Set: true, Valid: true, Value: "indoor"}
		}
	}
	rawGood, _ := json.Marshal(goodCfg)
	call(t, a, "POST", "/api/admin/settings", string(rawGood), 200, c, csrf)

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
	}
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
		SensorsReady: true, OutdoorTempNow: -15, OutdoorLagNow: -15, IndoorTempNow: 14.5,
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
	_, adv3 := buildTiming(timingInput{
		Now: baseTS, Config: cfg, Model: modelMed, Prices: prices,
		SensorsReady: true, OutdoorTempNow: -10, OutdoorLagNow: -10, IndoorTempNow: 11.0,
	})
	if len(adv3.Peaks) != 1 || adv3.Peaks[0].Coast == nil || adv3.Peaks[0].Coast.Mode != "preheat" {
		t.Fatalf("expected preheat advice for building needing preheat, got %+v", adv3.Peaks[0].Coast)
	}
	if adv3.Peaks[0].Coast.PreheatStart == nil || *adv3.Peaks[0].Coast.PreheatStart != baseTS+4*900 {
		t.Fatalf("expected preheat in 01:00-04:00 cheap window, got %+v", adv3.Peaks[0].Coast)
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

	res, err := fitFromHourly(hours)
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
	if !res.DailyPoints[10].Flagged {
		t.Fatalf("expected outlier day 10 to be flagged |z|>3, got z=%.2f", res.DailyPoints[10].ZScore)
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
	kneeRes, err := fitFromHourly(kneeHours)
	check(t, err)
	if !kneeRes.OK || kneeRes.Candidate == nil || kneeRes.Candidate.KneeC == nil || kneeRes.Candidate.UAColdKWPerK == nil {
		t.Fatalf("expected cold knee to be detected and accepted: %+v", kneeRes.Candidate)
	}
	if *kneeRes.Candidate.UAColdKWPerK <= kneeRes.Candidate.UAKWPerK+0.10 {
		t.Fatalf("expected steeper cold UA, got ua=%.3f ua_cold=%.3f", kneeRes.Candidate.UAKWPerK, *kneeRes.Candidate.UAColdKWPerK)
	}

	// Insufficient data guard: only 10 days -> must return insufficient=true.
	shortRes, err := fitFromHourly(hours[:10*24])
	check(t, err)
	if shortRes.OK || !shortRes.Insufficient || shortRes.Candidate != nil {
		t.Fatalf("expected insufficient data guard on 10 days: %+v", shortRes)
	}

	// Cool-down tau cross-check: synthetic 6-hour exponential cool-down with tau=20h.
	var times []int64
	var tIn, tOut []float64
	trueTau := 20.0
	for i := 0; i < 16; i++ { // 8 hours at 30-min steps
		times = append(times, startDay+int64(i)*1800)
		tOut = append(tOut, -10.0)
		tIn = append(tIn, -10.0+25.0*math.Exp(-float64(i)*0.5/trueTau))
	}
	tc := detectCooldownTau(times, tIn, tOut, floatPtr(21.0))
	if tc.Episodes != 1 || tc.EmpiricalTauHours == nil || math.Abs(*tc.EmpiricalTauHours-trueTau) > 0.5 || tc.Warning != "" {
		t.Fatalf("unexpected matching tau check: %+v", tc)
	}
	tcWarn := detectCooldownTau(times, tIn, tOut, floatPtr(50.0))
	if tcWarn.Warning == "" {
		t.Fatalf("expected >40%% disagreement warning, got %+v", tcWarn)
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

const meterFilesEnv = "RUUVIDASH_TEST_METER_FILES"

// localEnv reads a setting from the environment, falling back to the ignored .env.local.
func localEnv(key string) string {
	if v := os.Getenv(key); v != "" {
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

// TestLocalMeterFilesImportAndModelFit runs the import and fit on your own meter exports,
// listed comma-separated in RUUVIDASH_TEST_METER_FILES. All files must hold the same readings,
// e.g. an XLSX export and its CSV twin.
func TestLocalMeterFilesImportAndModelFit(t *testing.T) {
	var paths []string
	for p := range strings.SplitSeq(localEnv(meterFilesEnv), ",") {
		if p = strings.TrimSpace(p); p != "" {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		t.Skip(meterFilesEnv + " is not set")
	}
	var parsed []*parsedMeterFile
	var refBytes []byte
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
	ref := parsed[0]
	if len(ref.Rows) < 35*24 || ref.ResolutionSec != 3600 {
		t.Skipf("model fit below needs at least 35 days of hourly rows, got %d rows at %d s", len(ref.Rows), ref.ResolutionSec)
	}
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
			t.Fatalf("%s: %d rows, %s has %d", paths[f+1], len(other.Rows), paths[0], len(ref.Rows))
		}
		for i := range ref.Rows {
			a, b := ref.Rows[i], other.Rows[i]
			if a.Start != b.Start || a.End != b.End || math.Abs(a.KWh-b.KWh) > 1e-6 {
				t.Fatalf("row %d differs between %s and %s: %+v vs %+v", i, paths[0], paths[f+1], a, b)
			}
		}
	}

	// HTTP import (dry run, then commit), fit and activation.
	a := isolated(t)
	c, csrf := signIn(t, a)
	call(t, a, "POST", "/api/admin/energy", `{"enabled":true,"public_visible":true,"area":"FI","price_source":"elering","forecast_source":"","vat_percent":25.5,"margin_c":0.5,"transfer_day_c":4.2,"transfer_night_c":2.1,"tax_c":2.8,"comfort_floor":10,"frost_floor":5}`, 200, c, csrf)

	name := filepath.Base(paths[0])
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

	// Synthetic sensor readings derived from the meter rows exercise the SQLite join, coverage
	// filter, daily aggregation, fit and activation. They do not validate the model.
	tx, err := a.BeginTx(t.Context(), nil)
	check(t, err)
	q := a.WithTx(tx)
	check(t, q.Register(t.Context(), "ULKO"))
	check(t, q.Register(t.Context(), "SISA"))
	_, err = tx.Exec("UPDATE sensors SET name='Ulko', role='outdoor' WHERE mac='ULKO'")
	check(t, err)
	_, err = tx.Exec("UPDATE sensors SET name='Tupa', role='indoor' WHERE mac='SISA'")
	check(t, err)
	// Insert 2 samples per hour (every 30 min -> 100% hourly coverage with 1800s maxGap or 4/h with 900s) for 35 winter/spring days.
	stmt, err := tx.Prepare("INSERT INTO readings(mac, stamp, measured, received, temperature, humidity, pressure, provisional) VALUES(?,?,?,?,?,50,101.3,0)")
	check(t, err)
	for i := 0; i < 35*24; i++ {
		mr := ref.Rows[i]
		tIn := 15.0 + 1.5*math.Sin(float64(i)/72.0)
		dT := max(0.0, (mr.KWh-0.40)/0.20)
		tOut := tIn - dT + 0.8*math.Sin(float64(i)*0.31)
		for offset := int64(0); offset < 3600; offset += 900 {
			ts := mr.Start + offset
			_, err = stmt.Exec("ULKO", ts, ts, ts, tOut)
			check(t, err)
			_, err = stmt.Exec("SISA", ts, ts, ts, tIn)
			check(t, err)
		}
	}
	check(t, stmt.Close())
	check(t, tx.Commit())

	// Fit model via HTTP endpoint (must NOT activate automatically).
	wFit := call(t, a, "POST", "/api/admin/energy/fit", "{}", 200, c, csrf)
	var fitRes modelFitResult
	check(t, json.Unmarshal(wFit.Body.Bytes(), &fitRes))
	if !fitRes.OK || fitRes.Candidate == nil || fitRes.Candidate.Active {
		t.Fatalf("expected inactive fitted candidate: %+v", fitRes)
	}
	if fitRes.Candidate.UAKWPerK < 0.16 || fitRes.Candidate.UAKWPerK > 0.25 {
		t.Fatalf("unexpected fitted UA: %.4f", fitRes.Candidate.UAKWPerK)
	}
	if fitRes.Candidate.R2 == nil || *fitRes.Candidate.R2 < 0.85 || fitRes.Candidate.CVRMSE == nil || *fitRes.Candidate.CVRMSE > 15.0 {
		t.Fatalf("unexpected fitted metrics: R2=%v CVRMSE=%v", fitRes.Candidate.R2, fitRes.Candidate.CVRMSE)
	}
	if fitRes.PeriodStats == nil || fitRes.PeriodStats.CaptureRatio == nil {
		t.Fatalf("expected periodStats with captureRatio: %+v", fitRes.PeriodStats)
	}

	// Activate candidate explicitly via POST /api/admin/energy/activate.
	actBody := fmt.Sprintf(`{"id":%d}`, fitRes.Candidate.ID)
	call(t, a, "POST", "/api/admin/energy/activate", actBody, 200, c, csrf)

	// Verify active model switched and GET /api/admin/energy includes activeReport!
	wAdmEnergy := call(t, a, "GET", "/api/admin/energy", "", 200, c, "")
	var admEnergy adminEnergyResponse
	check(t, json.Unmarshal(wAdmEnergy.Body.Bytes(), &admEnergy))
	if admEnergy.ActiveReport == nil || admEnergy.ActiveReport.Candidate == nil || admEnergy.ActiveReport.Candidate.ID != fitRes.Candidate.ID {
		t.Fatalf("expected activated model in adminEnergy: %+v", admEnergy.ActiveReport)
	}
	if len(admEnergy.Imports) != 1 || admEnergy.MeterStats.Count != int64(len(ref.Rows)) {
		t.Fatalf("unexpected imports/stats: %+v %+v", admEnergy.Imports, admEnergy.MeterStats)
	}
}

func TestBurnRateMeasuredTrailingAndClockChange(t *testing.T) {
	a := isolated(t)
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
	_, err = tx.Exec("UPDATE sensors SET name='Outdoor', role='outdoor' WHERE mac='OUT'")
	check(t, err)
	_, err = tx.Exec("UPDATE sensors SET name='Indoor', role='indoor' WHERE mac='IN'")
	check(t, err)

	// 5 trailing days at 0 °C outdoor (15 °C indoor) and 100 EUR/MWh spot,
	// vs today at -15 °C outdoor (2x colder ΔT!) and 200 EUR/MWh spot (2x pricier!).
	rStmt, err := tx.Prepare("INSERT INTO readings(mac, stamp, measured, received, temperature, humidity, pressure, provisional) VALUES(?,?,?,?,?,50,101.3,0)")
	check(t, err)
	pStmt, err := tx.Prepare(`INSERT INTO spot_prices(area, start, "end", eur_mwh, source, fetched) VALUES('FI',?,?,?,'elering',?)`)
	check(t, err)
	for ts := dayStart - 5*86400; ts < dayEnd; ts += 3600 {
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
	if snap.Burn.Comparison == nil || snap.Burn.Comparison.TrailingDays != 5 {
		t.Fatalf("expected 5-day trailing comparison: %+v", snap.Burn.Comparison)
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
	impID, err := a.InsertMeterImport(t.Context(), db.InsertMeterImportParams{
		Sha256: []byte("today-meter"), Filename: "today.csv", Imported: now, Rows: 23, First: dayStart, Last: dayEnd,
	})
	check(t, err)
	for ts := dayStart; ts < dayEnd; ts += 3600 {
		check(t, a.UpsertMeterReading(t.Context(), db.UpsertMeterReadingParams{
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
		case i >= 68 && i < 80:
			eur = 260
		}
		prices = append(prices, db.SpotPrice{Area: "FI", Start: st, End: st + 900, EurMwh: eur, Source: "elering"})
	}
	peakStart, peakEnd := baseTS+68*900, baseTS+80*900

	baseOnly := thermalModel{BaseKW: 0.4}
	_, adv := buildTiming(timingInput{
		Now: baseTS, Config: cfg, Model: baseOnly, Prices: prices,
		SensorsReady: true, OutdoorTempNow: -10, OutdoorLagNow: -10, IndoorTempNow: 20,
	})
	if len(adv.Peaks) != 1 || adv.Peaks[0].EstKWh != 0 || adv.Peaks[0].AtStakeEur != 0 {
		t.Fatalf("base load must not count as shiftable heating: %+v", adv.Peaks)
	}

	capC := 6.0
	tau := 30.0
	model := thermalModel{BaseKW: 0.4, UAKWPerK: 0.2, CapacityKWhPerK: &capC}
	_, adv = buildTiming(timingInput{
		Now: baseTS, Config: cfg, Model: model, Prices: prices,
		SensorsReady: true, OutdoorTempNow: -10, OutdoorLagNow: -10, IndoorTempNow: 11,
	})
	if len(adv.Peaks) != 1 || adv.Peaks[0].Coast == nil || adv.Peaks[0].Coast.Mode != "preheat" {
		t.Fatalf("expected preheat advice: %+v", adv.Peaks)
	}
	coast := adv.Peaks[0].Coast
	coastHours := float64(peakEnd-*coast.PreheatEnd) / 3600
	if *coast.PreheatEnd > peakStart || coastIndoorTemp(11+*coast.PreheatDeltaC, -10, coastHours, tau) < cfg.ComfortFloor {
		t.Fatalf("pre-heat at %s–%s +%.1f °C cannot carry the building through the 17:00 peak",
			helsinkiHHMM(*coast.PreheatStart), helsinkiHHMM(*coast.PreheatEnd), *coast.PreheatDeltaC)
	}
}
