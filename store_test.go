// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func boot(t *testing.T, path, password string) *app {
	t.Helper()
	t.Setenv("RUUVIDASH_RECORD_INTERVAL_SECONDS", "")
	return bootWithInterval(t, path, password)
}

type blockNetworkTransport struct{}

func (blockNetworkTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, fmt.Errorf("unexpected outbound network request in test")
}

func bootWithInterval(t *testing.T, path, password string) *app {
	t.Helper()
	for _, k := range []string{"RUUVIDASH_LOCAL_BRIDGE", "RUUVIDASH_TRUSTED_PROXY", "RUUVIDASH_GATEWAY", "RUUVIDASH_GATEWAY_AUTHORIZATION", "RUUVIDASH_SECRET_KEY", "OPENAI_API_KEY", "RUUVIDASH_LIVE_STALE_SECONDS", "RUUVIDASH_ELERING_URL", "RUUVIDASH_PORSSISAHKO_URL", "RUUVIDASH_FMI_URL"} {
		t.Setenv(k, "")
	}
	s, err := openStore(path)
	check(t, err)
	t.Cleanup(func() { s.Close() })
	a, err := newApp(s, password)
	check(t, err)
	a.energyClient.Transport = blockNetworkTransport{}
	a.allowBackfill = false
	return a
}

func isolated(t *testing.T) *app {
	return boot(t, filepath.Join(t.TempDir(), "test.db"), " secret ☀ ")
}

func call(t *testing.T, a *app, method, path, body string, status int, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:1234"
	if cookie != nil {
		req.AddCookie(cookie)
	}
	req.Header.Set("X-CSRF-Token", csrf)
	req.Header.Set("X-Ruuvi-Login", "1")
	req.Header.Set("Content-Type", "application/json")
	if strings.HasPrefix(body, "password=") {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	w := httptest.NewRecorder()
	a.routes().ServeHTTP(w, req)
	if w.Code != status {
		t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, status, w.Body.String())
	}
	return w
}

func post(t *testing.T, a *app, body string, status int) *httptest.ResponseRecorder {
	t.Helper()
	return call(t, a, "POST", "/request", body, status, nil, "")
}

func sample(at int64, value float64) string {
	return fmt.Sprintf(`{"data":{"gw_mac":"GW","tags":{"AA":{"id":"AA","temperature":%f,"humidity":50,"pressure":101325,"timestamp":%d}}}}`, value, at)
}

func count(t *testing.T, a *app, want int64) {
	t.Helper()
	d, err := a.Diagnostics(t.Context())
	check(t, err)
	if d.Samples != want {
		t.Fatalf("got %d samples, want %d", d.Samples, want)
	}
}

func TestGatewayFixture(t *testing.T) {
	a := isolated(t)
	data, err := os.ReadFile("testdata/gateway.json")
	check(t, err)
	want, err := os.ReadFile("testdata/gateway-response.json")
	check(t, err)
	for _, total := range []int64{2, 3} {
		w := post(t, a, string(data), 200)
		assertSameJSON(t, w.Body.Bytes(), want)
		count(t, a, total)
	}
	sensors, err := a.list(t.Context(), false)
	check(t, err)
	if len(sensors) != 2 || sensors[0].Latest.Pressure != 101.325 || sensors[0].Latest.Temperature != -6.1 || sensors[1].Latest.Pressure != 99.58 {
		t.Fatal(sensors)
	}
}

func TestMalformedPacketDoesNotClaimGateway(t *testing.T) {
	a := isolated(t)
	for _, x := range []string{"", "null", "[]", "{}", "{", "{}{}",
		`{"data":{"gw_mac":"wrong","tags":{"A":{"id":"A","pressure":4}}}}`,
		strings.Replace(sample(1, 1), "101325", "1e999", 1),
		strings.Replace(sample(1, 1), "101325", "NaN", 1),
		strings.Replace(sample(1, 1), "101325", "null", 1),
		sample(time.Now().Unix()+400, 1)} {
		post(t, a, x, 400)
	}
	gateways, err := a.Gateways(t.Context())
	check(t, err)
	if len(gateways) != 0 {
		t.Fatal(gateways)
	}
	count(t, a, 0)
}

func TestLateArrivalAndReplayAcrossRestart(t *testing.T) {
	a := isolated(t)
	post(t, a, sample(200, 20), 200)
	post(t, a, sample(100, 10), 200)
	post(t, a, sample(200, 99), 200)
	count(t, a, 2)
	check(t, a.Close())
	b := boot(t, a.path, "")
	post(t, b, sample(200, 30), 200)
	post(t, b, strings.Replace(sample(300, 25), "GW", "other", 1), 403)
	count(t, b, 2)
	reading, err := b.Latest(t.Context(), "AA")
	check(t, err)
	if reading.Measured != 200 || reading.Temperature != 20 || reading.Received <= 200 {
		t.Fatal(reading)
	}
}

func TestIngestRollbackAndRetry(t *testing.T) {
	a := isolated(t)
	_, err := a.Exec(`CREATE TRIGGER fail BEFORE INSERT ON readings WHEN NEW.mac='34:BC:45' BEGIN SELECT RAISE(FAIL,'private detail'); END`)
	check(t, err)
	data, err := os.ReadFile("testdata/gateway.json")
	check(t, err)
	w := post(t, a, string(data), 500)
	if strings.Contains(w.Body.String(), "private detail") {
		t.Fatal(w.Body)
	}
	count(t, a, 0)
	gateways, err := a.Gateways(t.Context())
	check(t, err)
	if len(gateways) != 0 {
		t.Fatal("gateway not rolled back")
	}
	_, err = a.Exec("DROP TRIGGER fail")
	check(t, err)
	post(t, a, string(data), 200)
	count(t, a, 2)
}

func TestConcurrentIngestion(t *testing.T) {
	a := isolated(t)
	var wg sync.WaitGroup
	for i := range 80 {
		wg.Go(func() {
			var p packet
			if err := json.Unmarshal([]byte(sample(100+int64(i%20), float64(i))), &p); err != nil {
				t.Error(err)
				return
			}
			if _, err := a.ingest(context.Background(), p, 300); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	count(t, a, 20)
	latest, err := a.Latest(t.Context(), "AA")
	check(t, err)
	if latest.Measured != 119 {
		t.Fatal(latest)
	}
}

func TestGraphAndRetention(t *testing.T) {
	a := isolated(t)
	for _, v := range []float64{10, 30, 20} {
		post(t, a, sample(int64(100+v/10), v), 200)
	}
	for _, m := range []string{"humidity", "temperature", "pressure"} {
		series, err := a.history(t.Context(), 100, 86500, m)
		check(t, err)
		if len(series["AA"]) != 1 {
			t.Fatal(series)
		}
		b := series["AA"][0]
		if b.Count != 3 || b.Temperature != 20 || m == "temperature" && (b.High != 30 || b.Low != 10) {
			t.Fatal(b)
		}
	}
	call(t, a, "GET", "/api/history?metric=unknown&start=1&end=2", "", 400, nil, "")
	call(t, a, "GET", "/api/history?metric=pressure&start=3&end=2", "", 400, nil, "")
	check(t, a.retain(t.Context(), time.Unix(365*86400+102, 0)))
	count(t, a, 2)
}

func TestMigrationSafety(t *testing.T) {
	for _, statement := range []string{"PRAGMA user_version=999", "CREATE TABLE data(mac TEXT)"} {
		path := filepath.Join(t.TempDir(), "db")
		conn, err := sql.Open("sqlite", path)
		check(t, err)
		_, err = conn.Exec(statement)
		check(t, err)
		check(t, conn.Close())
		if s, err := openStore(path); err == nil {
			s.Close()
			t.Fatal("accepted incompatible database")
		}
	}
	a := isolated(t)
	var mode string
	check(t, a.QueryRow("PRAGMA journal_mode").Scan(&mode))
	if mode != "wal" {
		t.Fatal(mode)
	}
	var version int
	check(t, a.QueryRow("PRAGMA user_version").Scan(&version))
	if version != 17 {
		t.Fatal(version)
	}
}

func TestGatewayNumericStringsAndUnknownFields(t *testing.T) {
	a := isolated(t)
	post(t, a, `{"data":{"gw_mac":"gw","tags":{"A":{"id":"A","pressure":"100000","temperature":"-4.25","humidity":"50","timestamp":"123","rssi":-82}}}}`, 200)
	r, err := a.Latest(t.Context(), "A")
	check(t, err)
	if r.Measured != 123 || r.Pressure != 100 || r.Temperature != -4.25 {
		t.Fatal(r)
	}
}

func TestAccelerationMigrationAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "upgrade.db")
	conn, err := sql.Open("sqlite", path)
	check(t, err)
	core, err := migrations.ReadFile("migrations/001_core.sql")
	check(t, err)
	_, err = conn.Exec(string(core) + `
		INSERT INTO sensors(mac) VALUES ('AA');
		INSERT INTO readings(mac,measured,received,temperature,humidity,pressure) VALUES ('AA',100,100,21,50,100);
		PRAGMA user_version=1;`)
	check(t, err)
	check(t, conn.Close())
	t.Setenv("RUUVIDASH_ACCEL_UNIT", "g")
	a := boot(t, path, "")
	activity, err := a.Activity(t.Context())
	check(t, err)
	if len(activity) != 1 || activity[0].First != 100 || activity[0].Last != 100 || activity[0].Samples != 1 {
		t.Fatal(activity)
	}
	old, err := a.Latest(t.Context(), "AA")
	check(t, err)
	if old.Temperature != 21 || old.AccelX.Valid || old.AccelY.Valid || old.AccelZ.Valid || old.Acceleration.Valid {
		t.Fatal(old)
	}
	withAxes := func(at int64, axes string) string {
		return strings.Replace(sample(at, 21), `"timestamp"`, axes+`,"timestamp"`, 1)
	}
	post(t, a, withAxes(105, `"accelX":0,"accelY":-0.6,"accelZ":"0.8"`), 200)
	post(t, a, withAxes(104, `"accelX":0,"accelY":0.6,"accelZ":-0.8`), 200)
	post(t, a, withAxes(103, `"accelX":-0.75,"accelY":null`), 200)
	post(t, a, withAxes(105, `"accelX":1`), 200)
	check(t, a.Close())
	a = boot(t, path, "")
	count(t, a, 4)
	w := call(t, a, "GET", "/api/overview", "", 200, nil, "")
	var view struct{ Sensors []sensor }
	check(t, json.Unmarshal(w.Body.Bytes(), &view))
	p := view.Sensors[0].Latest
	if p.Time != 105 || p.AccelX == nil || *p.AccelX != 0 || p.AccelY == nil || *p.AccelY != -0.6 ||
		p.AccelZ == nil || *p.AccelZ != 0.8 || p.Acceleration == nil || *p.Acceleration != 1 {
		t.Fatal(w.Body)
	}
	for _, test := range []struct {
		metric          string
		count           int64
		low, mean, high float64
	}{
		{"acceleration", 2, 1, 1, 1},
		{"accelX", 3, -0.75, -0.25, 0},
		{"accelY", 2, -0.6, 0, 0.6},
		{"accelZ", 2, -0.8, 0, 0.8},
		{"temperature", 4, 21, 21, 21},
	} {
		series, err := a.history(t.Context(), 100, 86500, test.metric)
		check(t, err)
		if len(series["AA"]) != 1 {
			t.Fatal(test.metric, series)
		}
		b := series["AA"][0]
		if b.Count != test.count || b.Low != test.low || b.Mean != test.mean || b.High != test.high {
			t.Fatal(test.metric, b)
		}
	}
	post(t, a, sample(106, 22), 200)
	rows, err := a.list(t.Context(), false)
	check(t, err)
	if p := rows[0].Latest; p.AccelX != nil || p.AccelY != nil || p.AccelZ != nil || p.Acceleration != nil {
		t.Fatal("previous axes leaked into a later reading")
	}
	_, err = a.Exec("UPDATE sensors SET hidden=1")
	check(t, err)
	series, err := a.history(t.Context(), 100, 86500, "accelX")
	check(t, err)
	if len(series) != 0 {
		t.Fatal(series)
	}
}

func TestMilliGAndInvalidAcceleration(t *testing.T) {
	t.Setenv("RUUVIDASH_ACCEL_UNIT", "mg")
	a := isolated(t)
	data, err := os.ReadFile("testdata/gateway.json")
	check(t, err)
	for _, bad := range []string{"1e999", "1e200", `"invalid"`, "false"} {
		post(t, a, strings.Replace(string(data), `"accelZ":1000`, `"accelZ":`+bad, 1), 400)
	}
	count(t, a, 0)
	post(t, a, string(data), 200)
	r, err := a.Latest(t.Context(), "12:AB:34")
	check(t, err)
	if !r.AccelX.Valid || r.AccelX.Float64 != 0 || r.AccelY.Float64 != -0.01 || r.AccelZ.Float64 != 1 {
		t.Fatal(r)
	}
}

func TestGatewayMigrationFromV4(t *testing.T) {
	setupV4 := func(t *testing.T, extraSQL string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "v4.db")
		conn, err := sql.Open("sqlite", path)
		check(t, err)
		for _, name := range []string{"001_core.sql", "002_acceleration.sql", "003_lifecycle.sql", "004_gateway.sql"} {
			script, err := migrations.ReadFile("migrations/" + name)
			check(t, err)
			_, err = conn.Exec(string(script))
			check(t, err)
		}
		_, err = conn.Exec(extraSQL + "\nPRAGMA user_version=4;")
		check(t, err)
		check(t, conn.Close())
		return path
	}

	pairedPath := setupV4(t, `UPDATE config SET gateway=' aa:bb:cc ', last_post=1700000123, last_authorization=1 WHERE id=1;`)
	t.Setenv("RUUVIDASH_RECORD_INTERVAL_SECONDS", "90")
	a := bootWithInterval(t, pairedPath, "")
	policy, err := a.Recording(t.Context())
	check(t, err)
	if policy.RecordIntervalSeconds != 90 || policy.RecordOnChange || policy.MaxIntervalSeconds != 300 {
		t.Fatal("upgrade lost recording interval", policy)
	}
	gateways, err := a.Gateways(t.Context())
	check(t, err)
	if len(gateways) != 1 || gateways[0].Mac != "AA:BB:CC" || gateways[0].LastPost != 1700000123 ||
		!gateways[0].LastAuthorization.Valid || !gateways[0].LastAuthorization.Bool {
		t.Fatal(gateways)
	}
	post(t, a, strings.Replace(sample(100, 20), "GW", "aa:bb:cc", 1), 200)
	post(t, a, strings.Replace(sample(101, 21), "GW", "other", 1), 403)
	count(t, a, 1)

	emptyPath := setupV4(t, `UPDATE config SET gateway='   ', last_post=0 WHERE id=1;`)
	b := boot(t, emptyPath, "")
	empty, err := b.Gateways(t.Context())
	check(t, err)
	if len(empty) != 0 {
		t.Fatal(empty)
	}
	post(t, b, strings.Replace(sample(100, 20), "GW", "first", 1), 200)
	paired, err := b.Gateways(t.Context())
	check(t, err)
	if len(paired) != 1 || paired[0].Mac != "FIRST" {
		t.Fatal(paired)
	}
}

func TestRecordInterval(t *testing.T) {
	t.Setenv("RUUVIDASH_RECORD_INTERVAL_SECONDS", "60")
	path := filepath.Join(t.TempDir(), "sampled.db")
	a := bootWithInterval(t, path, "")
	post(t, a, sample(100, 10), 200)
	post(t, a, sample(120, 12), 200)
	post(t, a, sample(120, 99), 200)
	count(t, a, 2)
	check(t, a.Close())

	t.Setenv("RUUVIDASH_RECORD_INTERVAL_SECONDS", "invalid-after-first-start")
	a = bootWithInterval(t, path, "")
	r, err := a.Latest(t.Context(), "AA")
	check(t, err)
	if !r.Provisional || r.Temperature != 12 {
		t.Fatal(r)
	}
	w := post(t, a, sample(159, 15), 200)
	var ack receipt
	check(t, json.Unmarshal(w.Body.Bytes(), &ack))
	if ack.Data["AA"].Temperature != 15 {
		t.Fatal(ack)
	}
	count(t, a, 2)
	post(t, a, sample(160, 16), 200)
	count(t, a, 2)
	r, err = a.Latest(t.Context(), "AA")
	check(t, err)
	if r.Provisional || r.Measured != 160 {
		t.Fatal(r)
	}

	post(t, a, sample(280, 28), 200)
	post(t, a, sample(219, 21), 200)
	post(t, a, sample(221, 22), 200)
	count(t, a, 3)
	post(t, a, sample(220, 22), 200)
	count(t, a, 4)
	r, err = a.Latest(t.Context(), "AA")
	check(t, err)
	if r.Measured != 280 {
		t.Fatal(r)
	}
}

func TestRecordIntervalBySensorAndArrival(t *testing.T) {
	t.Setenv("RUUVIDASH_RECORD_INTERVAL_SECONDS", "60")
	a := bootWithInterval(t, filepath.Join(t.TempDir(), "test.db"), "")
	var p packet
	check(t, json.Unmarshal([]byte(strings.Replace(sample(1, 10), `"timestamp":1`, `"timestamp":null`, 1)), &p))
	for _, now := range []int64{100, 120, 120, 159, 160} {
		if now == 120 {
			p.Data.Tags["BB"] = p.Data.Tags["AA"]
		}
		result, err := a.ingest(t.Context(), p, now)
		check(t, err)
		if result.inserted != int64(len(p.Data.Tags)) {
			t.Fatal(result)
		}
	}
	count(t, a, 4)
	for mac, provisional := range map[string]bool{"AA": false, "BB": true} {
		r, err := a.Latest(t.Context(), mac)
		check(t, err)
		if r.Measured != 160 || r.Provisional != provisional {
			t.Fatal(r)
		}
	}
}

func TestInvalidRecordInterval(t *testing.T) {
	for _, raw := range []string{"-1", "1.5", "60s", "4294967296"} {
		t.Setenv("RUUVIDASH_RECORD_INTERVAL_SECONDS", raw)
		if s, err := openStore(filepath.Join(t.TempDir(), "test.db")); err == nil {
			s.Close()
			t.Fatalf("accepted interval %q", raw)
		}
	}
}

func TestEnergyMigrationFromV11KeepsData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v11.db")
	conn, err := sql.Open("sqlite", path)
	check(t, err)
	scripts, err := migrations.ReadDir("migrations")
	check(t, err)
	for _, entry := range scripts[:11] {
		script, err := migrations.ReadFile("migrations/" + entry.Name())
		check(t, err)
		_, err = conn.Exec(string(script))
		check(t, err)
	}
	_, err = conn.Exec(`UPDATE energy_config SET enabled=TRUE, public_visible=TRUE, max_heat_kw=6 WHERE id=1;
		INSERT INTO meter_imports(id, sha256, filename, imported, rows, first, last) VALUES (1, x'01', 'm.csv', 1, 1, 0, 3600);
		INSERT INTO meter_imports(id, sha256, filename, imported, rows, first, last) VALUES (2, x'02', 'q.csv', 2, 3, 900, 9000);
		INSERT INTO meter_readings(start, "end", kwh, import_id) VALUES (0, 3600, 2.5, 1);
		INSERT INTO meter_readings(start, "end", kwh, import_id) VALUES (900, 1800, 1, 2);
		INSERT INTO meter_readings(start, "end", kwh, import_id) VALUES (4200, 5100, 1, 2);
		INSERT INTO meter_readings(start, "end", kwh, import_id) VALUES (7200, 8100, 1e308, 2);
		INSERT INTO energy_models(created, kind, base_kw, ua_kw_per_k, active) VALUES (1, 'fit', 0.3, 0.15, TRUE);
		PRAGMA user_version=11;`)
	check(t, err)
	check(t, conn.Close())

	a := boot(t, path, "")
	cfg, err := a.EnergyConfig(t.Context(), "")
	check(t, err)
	if !cfg.Enabled || !cfg.PublicVisible || !cfg.MaxHeatKw.Valid || cfg.OccupiedTempC != 20 || cfg.ForecastOccupancy != "auto" {
		t.Fatalf("upgrade lost energy settings: %+v", cfg)
	}
	model, err := a.ActiveEnergyModel(t.Context(), "")
	check(t, err)
	if model.UaKwPerK != 0.15 || model.DailyBandPct.Valid {
		t.Fatalf("upgrade changed the active model: %+v", model)
	}
	stats, err := a.MeterReadingsStats(t.Context(), "")
	check(t, err)
	if stats.Count != 1 || stats.TotalKwh != 2.5 {
		t.Fatalf("upgrade must keep the valid reading and drop overlapping, off-grid and implausible ones: %+v", stats)
	}
}
