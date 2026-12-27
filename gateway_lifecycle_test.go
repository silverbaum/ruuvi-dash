// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func changeSites(t *testing.T, a *app, edit func(*settings)) {
	t.Helper()
	c, csrf := signIn(t, a)
	var adm struct{ Settings settings }
	check(t, json.Unmarshal(call(t, a, "GET", "/api/admin", "", 200, c, "").Body.Bytes(), &adm))
	edit(&adm.Settings)
	call(t, a, "POST", "/api/admin/settings", settingsUpdate(t, a, adm.Settings), 200, c, csrf)
}

// settingsUpdate encodes a save from a browser that has seen the current gateways.
func settingsUpdate(t *testing.T, a *app, s settings) string {
	t.Helper()
	gateways, err := a.Gateways(t.Context())
	check(t, err)
	ids := make([]int64, len(gateways))
	for i, g := range gateways {
		ids[i] = g.ID
	}
	raw, err := json.Marshal(struct {
		settings
		ExpectedGatewayIDs []int64 `json:"expected_gateway_ids"`
	}{s, ids})
	check(t, err)
	return string(raw)
}

func TestGatewayDeletionDoesNotResurrectSensors(t *testing.T) {
	a := isolated(t)
	ctx := t.Context()
	post(t, a, sample(100, 4), 200)
	changeSites(t, a, func(s *settings) {
		s.Gateways = append(s.Gateways, "CABIN")
		s.Sensors[0].Name = "Home Yard"
	})
	cabin := strings.NewReplacer("GW", "CABIN", "AA", "BB").Replace(sample(110, 22))
	post(t, a, cabin, 200)
	old, err := a.GatewayByMac(ctx, "GW")
	check(t, err)
	_, err = a.Exec(`UPDATE sensors SET pick='outdoor' WHERE mac='AA';
	INSERT INTO sensors(mac, gateway) VALUES('ORPHAN', 'MISSING');
	INSERT INTO readings(mac,measured,received,temperature,humidity,pressure) VALUES('ORPHAN',100,100,20,45,101)`)
	check(t, err)
	changeSites(t, a, func(s *settings) { s.Gateways = []string{"CABIN"} })
	for _, path := range []string{"/api/overview", "/api/history?metric=temperature&start=1&end=200", "/api/explore?start=1&end=200"} {
		body := call(t, a, "GET", path, "", 200, nil, "").Body.String()
		if !strings.Contains(body, "BB") || strings.Contains(body, "AA") || strings.Contains(body, "ORPHAN") || strings.Contains(body, "Home Yard") {
			t.Fatalf("%s returned %s", path, body)
		}
	}
	if _, err := a.GetSensor(ctx, "AA"); err != sql.ErrNoRows {
		t.Fatalf("removed sensor remains: %v", err)
	}
	post(t, a, sample(120, 21), 403)
	changeSites(t, a, func(s *settings) { s.Gateways = append(s.Gateways, "GW") })
	g, err := a.GatewayByMac(ctx, "GW")
	check(t, err)
	if g.ID <= old.ID {
		t.Fatal("gateway ID reused")
	}
	if _, err := a.Latest(ctx, "AA"); err != sql.ErrNoRows {
		t.Fatalf("old readings remain: %v", err)
	}
	post(t, a, sample(100, 15), 200)
	sn, err := a.GetSensor(ctx, "AA")
	check(t, err)
	r, err := a.Latest(ctx, "AA")
	check(t, err)
	if sn.Pick != "" || sn.Name != "" || r.Temperature != 15 {
		t.Fatalf("old data restored: %+v %+v", sn, r)
	}
}

func TestPublicEnergyRequiresVisibleOwnerAndFirstSiteAdoptsNotes(t *testing.T) {
	a := isolated(t)
	_, err := a.Exec("UPDATE energy_config SET enabled=TRUE, public_visible=TRUE, margin_c=7")
	check(t, err)
	expect := func(path string, cookie *http.Cookie, enabled bool) {
		t.Helper()
		var result energySnapshot
		check(t, json.Unmarshal(call(t, a, "GET", "/api/energy"+path, "", 200, cookie, "").Body.Bytes(), &result))
		if result.Enabled != enabled || result.PublicVisible != enabled {
			t.Fatalf("unexpected visibility for %s: %+v", path, result)
		}
	}
	c, _ := signIn(t, a)
	expect("", nil, false)
	expect("", c, true)
	changeSites(t, a, func(s *settings) { s.Site = "My House Site" })
	changeSites(t, a, func(s *settings) {
		s.Gateways = []string{"GW"}
		s.GatewaySites = map[string]string{"GW": ""}
	})
	gw, err := a.GatewayByMac(t.Context(), "GW")
	check(t, err)
	if gw.Site != "My House Site" {
		t.Fatalf("adopted site lost: %q", gw.Site)
	}
	explicit := fmt.Sprintf("?gateway=%d", gw.ID)
	expect("", nil, false)
	expect(explicit, nil, false)
	expect("", c, true)
	post(t, a, sample(100, 10), 200)
	expect("", nil, true)
	expect(explicit, nil, true)
	changeSites(t, a, func(s *settings) { s.Sensors[0].Hidden = true; s.GatewaySites["GW"] = "" })
	expect("", nil, false)
	expect(explicit, nil, false)
	gw, err = a.GatewayByMac(t.Context(), "GW")
	check(t, err)
	if gw.Site != "" {
		t.Fatal("could not intentionally clear site after pairing")
	}
}

func TestSharedAreaPriceSourceSurvivesSiteChanges(t *testing.T) {
	a := isolated(t)
	ctx := t.Context()
	changeSites(t, a, func(s *settings) { s.Gateways = []string{"CABIN", "HOME"} })
	c, csrf := signIn(t, a)
	set := func(gateway, source string) {
		t.Helper()
		gw, err := a.GatewayByMac(ctx, gateway)
		check(t, err)
		call(t, a, "POST", fmt.Sprintf("/api/admin/energy?gateway=%d", gw.ID),
			`{"enabled":true,"area":"FI","price_source":"`+source+`","comfort_floor":10,"frost_floor":5}`, 200, c, csrf)
	}
	set("CABIN", "elering")
	set("HOME", "porssisahko")
	changeSites(t, a, func(s *settings) { s.Gateways = append(s.Gateways, "NEW") })
	for _, mac := range []string{"CABIN", "HOME", "NEW"} {
		g, err := a.GatewayByMac(ctx, mac)
		check(t, err)
		var data adminEnergyResponse
		check(t, json.Unmarshal(call(t, a, "GET", fmt.Sprintf("/api/admin/energy?gateway=%d", g.ID), "", 200, c, "").Body.Bytes(), &data))
		if data.Config.PriceSource != "porssisahko" {
			t.Fatalf("source for %s: %s", mac, data.Config.PriceSource)
		}
	}
	changeSites(t, a, func(s *settings) { s.Gateways = []string{"CABIN", "NEW"} })
	var sources []string
	a.energyClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		sources = append(sources, r.URL.Host)
		return makeHTTPResponse(503, ""), nil
	})}
	for range 3 {
		a.pollEnergyOnce(ctx)
	}
	set("CABIN", "elering")
	for range 5 {
		a.pollEnergyOnce(ctx)
	}
	want := []string{"porssisahko", "porssisahko", "porssisahko", "elering", "elering", "elering", "porssisahko", "elering"}
	if len(sources) != len(want) {
		t.Fatalf("unexpected price requests: %v", sources)
	}
	for i, source := range want {
		if !strings.Contains(sources[i], source) {
			t.Fatalf("wrong price feed on poll %d: %v", i+1, sources)
		}
	}
}

func TestAmbiguousPicksLimitScans(t *testing.T) {
	a := isolated(t)
	now := int64(1700000000)
	a.nowFn = func() time.Time { return time.Unix(now, 0) }
	post(t, a, sample(now, 12), 200)
	gw, err := a.GatewayByMac(t.Context(), "GW")
	check(t, err)
	a.pollEnergyOnce(t.Context())
	start := now
	now += 900
	post(t, a, sample(now, 13), 200)
	a.pollEnergyOnce(t.Context())
	changeSites(t, a, func(s *settings) { s.Retention++ })
	if a.pickChecks[gw.ID].at != start {
		t.Fatal("unsettled sensor rescanned early")
	}
	now += pickCheckInterval
	a.pollEnergyOnce(t.Context())
	if a.pickChecks[gw.ID].at != now {
		t.Fatal("scan never retried")
	}
	now++
	changeSites(t, a, func(s *settings) { s.Sensors[0].Name = "Yard" })
	if a.pickChecks[gw.ID].at != now {
		t.Fatal("rename did not bypass the scan interval")
	}
}

func TestStaleSettingsCannotDeleteNewlyPairedGateway(t *testing.T) {
	a := isolated(t)
	c, csrf := signIn(t, a)
	var before struct{ Settings map[string]any }
	check(t, json.Unmarshal(call(t, a, "GET", "/api/admin", "", 200, c, "").Body.Bytes(), &before))
	before.Settings["expected_gateway_ids"] = []int64{}
	post(t, a, sample(100, 19), 200)
	raw, err := json.Marshal(before.Settings)
	check(t, err)
	call(t, a, "POST", "/api/admin/settings", string(raw), 409, c, csrf)
	count(t, a, 1)
	old, err := a.resolveGatewayID(t.Context(), nil, true)
	check(t, err)
	changeSites(t, a, func(s *settings) { s.Gateways = []string{} })
	post(t, a, sample(200, 21), 200)
	before.Settings["expected_gateway_ids"] = []int64{old.id}
	raw, err = json.Marshal(before.Settings)
	check(t, err)
	call(t, a, "POST", "/api/admin/settings", string(raw), 409, c, csrf)
	if old.requireCurrent(t.Context(), a.Queries) == nil {
		t.Fatal("stale site accepted after re-pairing")
	}
	count(t, a, 1)
}

func TestSettingsCannotRemoveGatewaysByOmission(t *testing.T) {
	a := isolated(t)
	ctx := t.Context()
	post(t, a, sample(100, 19), 200)
	before, err := a.GatewayByMac(ctx, "GW")
	check(t, err)
	policy, err := a.Settings(ctx)
	check(t, err)
	c, csrf := signIn(t, a)
	var adm struct{ Settings map[string]any }
	check(t, json.Unmarshal(call(t, a, "GET", "/api/admin", "", 200, c, "").Body.Bytes(), &adm))
	adm.Settings["retention"] = policy.Retention + 1
	delete(adm.Settings, "gateways")
	reject := func(status int, message string) {
		t.Helper()
		raw, err := json.Marshal(adm.Settings)
		check(t, err)
		if body := call(t, a, "POST", "/api/admin/settings", string(raw), status, c, csrf).Body.String(); !strings.Contains(body, message) {
			t.Fatalf("got %s, want %q", body, message)
		}
		gateways, err := a.Gateways(ctx)
		check(t, err)
		if len(gateways) != 1 || gateways[0] != before {
			t.Fatalf("gateways changed: %+v", gateways)
		}
		if sn, err := a.GetSensor(ctx, "AA"); err != nil || sn.Gateway != "GW" {
			t.Fatalf("sensor changed: %+v %v", sn, err)
		}
		count(t, a, 1)
		if now, err := a.Settings(ctx); err != nil || now.Retention != policy.Retention {
			t.Fatalf("settings partly saved: %+v %v", now, err)
		}
	}
	reject(400, "Gateways list is required")
	adm.Settings["gateways"] = nil
	reject(400, "Gateways list is required")
	for _, gateways := range [][]string{{}, {"OTHER"}} {
		adm.Settings["gateways"] = gateways
		reject(409, "Gateways changed.")
	}
}

func TestOmittedPriceSourceKeepsSharedChoice(t *testing.T) {
	a := isolated(t)
	ctx := t.Context()
	changeSites(t, a, func(s *settings) { s.Gateways = []string{"CABIN", "HOME"} })
	c, csrf := signIn(t, a)
	save := func(gateway, extra string, status int) {
		t.Helper()
		gw, err := a.GatewayByMac(ctx, gateway)
		check(t, err)
		call(t, a, "POST", fmt.Sprintf("/api/admin/energy?gateway=%d", gw.ID),
			`{"enabled":true,"area":"FI","margin_c":3,"comfort_floor":10,"frost_floor":5`+extra+`}`, status, c, csrf)
	}
	save("HOME", `,"price_source":"porssisahko"`, 200)
	save("CABIN", "", 200)
	save("CABIN", `,"price_source":""`, 200)
	save("CABIN", `,"price_source":"other"`, 400)
	source, err := a.AreaPriceSource(ctx, "FI")
	check(t, err)
	cabin, err := a.EnergyConfig(ctx, "CABIN")
	check(t, err)
	if source != "porssisahko" || !cabin.Enabled || cabin.MarginC != 3 {
		t.Fatalf("got source %q and settings %+v", source, cabin)
	}
}

func TestRemovingGatewayDeletesReportsUsingItsSensors(t *testing.T) {
	s := newAnalysisSites(t)
	kept := s.analyze(s.home, "kept", `,"sensors":["S2"]`, 200)
	s.analyze(s.home, "moved", `,"sensors":["S1"]`, 200)
	mixed := s.analyze(s.cabin, "mixed", "", 200)
	_, err := s.Exec("UPDATE analysis_reports SET gateway='' WHERE id=?", mixed.ID)
	check(t, err)
	_, err = s.Exec("INSERT INTO analysis_report_sensors(report_id, mac) VALUES(?, 'S2')", mixed.ID)
	check(t, err)
	s.moveSensor()
	s.expectReports(3)

	s.setGateways("HOME")
	s.expectReports(1)
	s.request("GET", "/api/analysis/reports/"+kept.ID, "", 200, nil)
}

// midRequest runs a change once the handler starts reading the body.
type midRequest struct {
	io.Reader
	change func()
}

func (m *midRequest) Read(p []byte) (int, error) {
	if m.change != nil {
		m.change()
		m.change = nil
	}
	return m.Reader.Read(p)
}

func TestEnergyWritesRejectGatewayReplacedMidRequest(t *testing.T) {
	a := isolated(t)
	ctx := t.Context()
	at := time.Now().Unix() - 60
	post(t, a, fmt.Sprintf(`{"data":{"gw_mac":"GW","tags":{
		"OUT":{"id":"OUT","temperature":-5,"humidity":80,"pressure":101300,"timestamp":%[1]d},
		"IN":{"id":"IN","temperature":16,"humidity":40,"pressure":101300,"timestamp":%[1]d}}}}`, at), 200)
	c, csrf := signIn(t, a)

	const days = 50
	start := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	outdoor := func(ts int64) float64 { return math.Abs(float64((ts-start)/86400%20-10))*2 - 20 }
	tx, err := a.BeginTx(ctx, nil)
	check(t, err)
	defer tx.Rollback()
	run := func(query string, args ...any) {
		t.Helper()
		_, err := tx.Exec(query, args...)
		check(t, err)
	}
	run("UPDATE sensors SET pick=CASE mac WHEN 'OUT' THEN 'outdoor' ELSE 'indoor' END")
	run(`INSERT INTO meter_imports(id,gateway,sha256,filename,imported,rows,first,last) VALUES(1,'GW',x'01','m.csv',1,?,?,?)`, days*24, start, start+days*86400)
	for ts := start; ts <= start+days*86400; ts += 1800 {
		for mac, temperature := range map[string]float64{"OUT": outdoor(ts), "IN": 16} {
			run("INSERT INTO readings(mac,measured,received,temperature,humidity,pressure) VALUES(?,?,?,?,50,101)", mac, ts, ts, temperature)
		}
		if ts%3600 == 0 && ts < start+days*86400 {
			run(`INSERT INTO meter_readings(gateway,start,"end",kwh,import_id) VALUES('GW',?,?,?,1)`, ts, ts+3600, 0.4+0.2*(16-outdoor(ts)))
		}
	}
	check(t, tx.Commit())
	var fit modelFitResult
	check(t, json.Unmarshal(call(t, a, "POST", "/api/admin/energy/fit", "{}", 200, c, csrf).Body.Bytes(), &fit))
	if !fit.OK || fit.Candidate == nil {
		t.Fatalf("fit failed before the gateway changed: %+v", fit)
	}

	replace := func() {
		_, err := a.Exec("DELETE FROM gateways WHERE mac='GW'; INSERT INTO gateways(mac) VALUES('GW')")
		check(t, err)
	}
	var upload bytes.Buffer
	form := multipart.NewWriter(&upload)
	part, err := form.CreateFormFile("file", "home.csv")
	check(t, err)
	_, err = io.WriteString(part, "Alkuaika;Kulutus (kWh)\n5.1.2026 0:00;1.5\n5.1.2026 1:00;2.5\n")
	check(t, err)
	check(t, form.Close())
	for _, tc := range []struct{ path, contentType, body string }{
		{"/import", form.FormDataContentType(), upload.String()},
		{"/activate", "application/json", fmt.Sprintf(`{"id":%d}`, fit.Candidate.ID)},
		{"", "application/json", `{"enabled":true,"area":"FI","margin_c":9,"comfort_floor":10,"frost_floor":5}`},
	} {
		r := httptest.NewRequest("POST", "https://localhost/api/admin/energy"+tc.path, &midRequest{strings.NewReader(tc.body), replace})
		r.AddCookie(c)
		r.Header.Set("X-CSRF-Token", csrf)
		r.Header.Set("Content-Type", tc.contentType)
		w := httptest.NewRecorder()
		a.routes().ServeHTTP(w, r)
		if w.Code != 409 || !strings.Contains(w.Body.String(), "Gateway changed.") {
			t.Fatalf("POST %s: %d %s", tc.path, w.Code, w.Body)
		}
	}
	// Fitting never reads its body. It takes the time once the model is ready to save.
	a.nowFn = func() time.Time {
		replace()
		return time.Now()
	}
	err = a.adminEnergyFitHandler(httptest.NewRecorder(), httptest.NewRequest("POST", "/api/admin/energy/fit", nil))
	a.nowFn = time.Now
	var p problem
	if !errors.As(err, &p) || p.code != 409 || !strings.Contains(p.message, "Gateway changed.") {
		t.Fatalf("fit saved to a replaced gateway: %v", err)
	}

	var imports, fits int
	check(t, a.QueryRow("SELECT (SELECT count(*) FROM meter_imports), (SELECT count(*) FROM energy_models WHERE kind='fit')").Scan(&imports, &fits))
	active, err := a.ActiveEnergyModel(ctx, "GW")
	check(t, err)
	cfg, err := a.EnergyConfig(ctx, "GW")
	check(t, err)
	if imports != 1 || fits != 1 || active.Kind != "seed" || cfg.Enabled || cfg.MarginC != 0 {
		t.Fatalf("a rejected write was saved: %d imports, %d fits, active %+v, settings %+v", imports, fits, active, cfg)
	}
}

func TestMigration017QuarantinesOldOrphansAndUnifiesSources(t *testing.T) {
	path := seedV15Database(t, `INSERT INTO gateways(mac) VALUES ('A'), ('B');
		INSERT INTO sensors(mac, gateway, pick) VALUES ('LOST', 'REMOVED', 'outdoor'), ('KEEP','B','indoor');
		INSERT INTO readings(mac,measured,received,temperature,humidity,pressure) VALUES ('LOST',100,100,20,45,101), ('KEEP',100,100,21,45,101);
		INSERT INTO analysis_reports(id, created_at, focus_start, focus_end, baseline_json, timezone, objective, model, reasoning_effort, prompt_version, schema_version, report_json, coverage_json, visualizations_json, request_id)
		VALUES ('r-lost', 100, 0, 100, '{}', 'UTC', 'overview', 'm', 'low', 'v', 3, '{}', '[]', '[]', 'req-lost'),
			('r-keep', 100, 0, 100, '{}', 'UTC', 'overview', 'm', 'low', 'v', 3, '{}', '[]', '[]', 'req-keep');
		INSERT INTO analysis_report_sensors(report_id, mac) VALUES ('r-lost', 'LOST'), ('r-keep', 'KEEP');`)
	conn, err := sql.Open("sqlite", path)
	check(t, err)
	migration, err := migrations.ReadFile("migrations/016_gateway_sites.sql")
	check(t, err)
	_, err = conn.Exec(string(migration) + `
		UPDATE energy_config SET enabled=(gateway='B'), price_source=CASE gateway WHEN 'B' THEN 'porssisahko' ELSE 'elering' END;
		UPDATE config SET site='stale global note';
		PRAGMA user_version=16;`)
	check(t, err)
	check(t, conn.Close())
	a := boot(t, path, "secret")
	ctx := t.Context()
	lost, err := a.GetSensor(ctx, "LOST")
	check(t, err)
	keep, err := a.GetSensor(ctx, "KEEP")
	check(t, err)
	if !lost.Hidden || lost.Gateway != "" || lost.Pick != "" || keep.Hidden || keep.Gateway != "B" || keep.Pick != "indoor" {
		t.Fatalf("bad migration: %+v %+v", lost, keep)
	}
	if lost.Ownership != "" || keep.Ownership == "" {
		t.Fatalf("got ownership %q for the orphan and %q for the owned sensor", lost.Ownership, keep.Ownership)
	}
	count(t, a, 2)
	for id, want := range map[string]bool{"r-lost": true, "r-keep": false} {
		var invalidated bool
		check(t, a.QueryRow("SELECT invalidated FROM analysis_reports WHERE id=?", id).Scan(&invalidated))
		if invalidated != want {
			t.Fatalf("report %s: invalidated is %t, want %t", id, invalidated, want)
		}
	}
	source, err := a.AreaPriceSource(ctx, "FI")
	check(t, err)
	if source != "porssisahko" {
		t.Fatalf("wrong migrated feed: %s", source)
	}
	cfg, err := a.Settings(ctx)
	check(t, err)
	if cfg.Site != "" {
		t.Fatal("global note survived")
	}
}
