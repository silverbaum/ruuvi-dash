// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/silverbaum/ruuvi-dash/internal/db"
)

func seedV15Database(t *testing.T, extraSQL string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "v15.db")
	conn, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)")
	check(t, err)
	entries, err := migrations.ReadDir("migrations")
	check(t, err)
	if len(entries) < 16 {
		t.Fatalf("expected at least 16 migrations, got %d", len(entries))
	}
	for _, e := range entries[:15] {
		script, err := migrations.ReadFile("migrations/" + e.Name())
		check(t, err)
		_, err = conn.Exec(string(script))
		check(t, err)
	}
	_, err = conn.Exec("PRAGMA user_version=15;")
	check(t, err)
	if extraSQL != "" {
		_, err = conn.Exec(extraSQL)
		check(t, err)
	}
	check(t, conn.Close())
	return path
}

func TestMigration016GatewaySites(t *testing.T) {
	t.Run("zero gateways keeps default slot and adopts on first pair", func(t *testing.T) {
		path := seedV15Database(t, `
			UPDATE config SET site='Unpaired Cabin', retention=365 WHERE id=1;
			UPDATE energy_config SET enabled=TRUE, public_visible=TRUE, margin_c=1.25, transfer_day_c=4.5 WHERE id=1;
			INSERT INTO weather_forecast(start, issued, temperature, source) VALUES (1700000000, 1699999000, -5.5, 'fmi');
			INSERT INTO meter_imports(id, sha256, filename, imported, rows, first, last) VALUES (1, x'aa', 'm.csv', 100, 1, 1700000000, 1700003600);
			INSERT INTO meter_readings(start, "end", kwh, import_id) VALUES (1700000000, 1700003600, 3.25, 1);
			INSERT INTO energy_models(created, kind, base_kw, ua_kw_per_k, active) VALUES (100, 'fit', 0.4, 0.14, TRUE);
		`)
		a := boot(t, path, "secret")
		ctx := t.Context()

		cfg, err := a.EnergyConfig(ctx, "")
		check(t, err)
		if !cfg.Enabled || !cfg.PublicVisible || cfg.MarginC != 1.25 || cfg.TransferDayC != 4.5 {
			t.Fatalf("lost energy config on 0-gw migration: %+v", cfg)
		}
		m, err := a.ActiveEnergyModel(ctx, "")
		check(t, err)
		if m.Kind != "fit" || m.UaKwPerK != 0.14 {
			t.Fatalf("lost active model on 0-gw migration: %+v", m)
		}
		stats, err := a.MeterReadingsStats(ctx, "")
		check(t, err)
		if stats.Count != 1 || stats.TotalKwh != 3.25 {
			t.Fatalf("lost meter readings on 0-gw migration: %+v", stats)
		}
		issued, err := a.ForecastIssued(ctx, "")
		check(t, err)
		if issued != 1699999000 {
			t.Fatalf("lost forecast on 0-gw migration: %d", issued)
		}

		// Pairing the first gateway adopts everything from '' into GW1.
		now := time.Now().Unix()
		post(t, a, fmt.Sprintf(`{"data":{"gw_mac":"GW1","tags":{"S1":{"id":"S1","temperature":20,"humidity":45,"pressure":101300,"timestamp":%d}}}}`, now-10), 200)

		gws, err := a.Gateways(ctx)
		check(t, err)
		if len(gws) != 1 || gws[0].ID != 1 || gws[0].Mac != "GW1" || gws[0].Site != "Unpaired Cabin" {
			t.Fatalf("unexpected adopted gateway: %+v", gws)
		}
		adoptedCfg, err := a.EnergyConfig(ctx, "GW1")
		check(t, err)
		if !adoptedCfg.Enabled || adoptedCfg.MarginC != 1.25 {
			t.Fatalf("energy config not adopted: %+v", adoptedCfg)
		}
		adoptedModel, err := a.ActiveEnergyModel(ctx, "GW1")
		check(t, err)
		if adoptedModel.Kind != "fit" || adoptedModel.UaKwPerK != 0.14 {
			t.Fatalf("energy model not adopted: %+v", adoptedModel)
		}
		adoptedStats, err := a.MeterReadingsStats(ctx, "GW1")
		check(t, err)
		if adoptedStats.Count != 1 || adoptedStats.TotalKwh != 3.25 {
			t.Fatalf("meter readings not adopted: %+v", adoptedStats)
		}
		adoptedIssued, err := a.ForecastIssued(ctx, "GW1")
		check(t, err)
		if adoptedIssued != 1699999000 {
			t.Fatalf("forecast not adopted: %d", adoptedIssued)
		}
		if _, err := a.EnergyConfig(ctx, ""); err != sql.ErrNoRows {
			t.Fatalf("expected empty default slot to be adopted, got err=%v", err)
		}
	})

	t.Run("single gateway migrates all energy data and site description", func(t *testing.T) {
		path := seedV15Database(t, `
			UPDATE config SET site='Nordic Home' WHERE id=1;
			INSERT INTO gateways(mac, name, last_post, last_authorization) VALUES ('GW-ONE', 'Home', 1700000100, TRUE);
			INSERT INTO sensors(mac, name, gateway, pick) VALUES ('OUT1', 'Yard', 'GW-ONE', 'outdoor'), ('IN1', 'Living', 'GW-ONE', 'indoor');
			UPDATE energy_config SET enabled=TRUE, public_visible=TRUE, margin_c=0.75, outdoor_sensor='OUT1', indoor_sensors='["IN1"]' WHERE id=1;
			INSERT INTO weather_forecast(start, issued, temperature, source) VALUES (1700000000, 1699999500, -8.0, 'fmi');
			INSERT INTO meter_imports(id, sha256, filename, imported, rows, first, last) VALUES (7, x'bb', 'home.csv', 200, 2, 1700000000, 1700007200);
			INSERT INTO meter_readings(start, "end", kwh, import_id) VALUES (1700000000, 1700003600, 2.0, 7), (1700003600, 1700007200, 3.0, 7);
			INSERT INTO energy_models(created, kind, base_kw, ua_kw_per_k, active) VALUES (200, 'fit', 0.5, 0.22, TRUE);
		`)
		a := boot(t, path, "secret")
		ctx := t.Context()

		gws, err := a.Gateways(ctx)
		check(t, err)
		if len(gws) != 1 || gws[0].ID != 1 || gws[0].Mac != "GW-ONE" || gws[0].Name != "Home" || gws[0].Site != "Nordic Home" || !gws[0].LastAuthorization.Valid || !gws[0].LastAuthorization.Bool {
			t.Fatalf("unexpected migrated gateway: %+v", gws)
		}
		settingsCfg, err := a.Settings(ctx)
		check(t, err)
		if settingsCfg.Site != "" {
			t.Fatalf("expected config.site cleared after migrating to gateways.site, got %q", settingsCfg.Site)
		}
		cfg, err := a.EnergyConfig(ctx, "GW-ONE")
		check(t, err)
		if !cfg.Enabled || cfg.MarginC != 0.75 || cfg.OutdoorSensor.String != "OUT1" || cfg.IndoorSensors.String != `["IN1"]` {
			t.Fatalf("unexpected migrated energy_config: %+v", cfg)
		}
		stats, err := a.MeterReadingsStats(ctx, "GW-ONE")
		check(t, err)
		if stats.Count != 2 || stats.TotalKwh != 5.0 {
			t.Fatalf("unexpected migrated meter readings: %+v", stats)
		}
		m, err := a.ActiveEnergyModel(ctx, "GW-ONE")
		check(t, err)
		if m.Kind != "fit" || m.UaKwPerK != 0.22 {
			t.Fatalf("unexpected migrated active model: %+v", m)
		}
	})

	t.Run("two gateways assigns singleton energy data to owner of configured roles and isolates other gateway", func(t *testing.T) {
		path := seedV15Database(t, `
			UPDATE config SET site='Shared Note' WHERE id=1;
			INSERT INTO gateways(mac, name, last_post) VALUES ('GW-A', 'House', 100), ('GW-B', 'Cabin', 200);
			INSERT INTO sensors(mac, name, gateway, pick) VALUES
				('A1', 'Hall', 'GW-A', ''),
				('B_OUT', 'Cabin Yard', 'GW-B', 'outdoor'),
				('B_IN', 'Cabin Room', 'GW-B', 'indoor');
			-- Manual outdoor_sensor points to GW-B, while indoor_sensors erroneously included A1 from GW-A.
			UPDATE energy_config SET enabled=TRUE, public_visible=TRUE, margin_c=2.1, outdoor_sensor='B_OUT', indoor_sensors='["A1","B_IN"]' WHERE id=1;
			INSERT INTO weather_forecast(start, issued, temperature, source) VALUES (1700000000, 1699999000, -12.0, 'fmi');
			INSERT INTO meter_imports(id, sha256, filename, imported, rows, first, last) VALUES (1, x'cc', 'cabin.csv', 300, 1, 1700000000, 1700003600);
			INSERT INTO meter_readings(start, "end", kwh, import_id) VALUES (1700000000, 1700003600, 4.5, 1);
			INSERT INTO energy_models(created, kind, base_kw, ua_kw_per_k, active) VALUES (300, 'fit', 0.3, 0.16, TRUE);
			INSERT INTO analysis_reports(id, created_at, focus_start, focus_end, baseline_json, timezone, objective, question, window_key, model, reasoning_effort, prompt_version, schema_version, stats_version, report_json, coverage_json, visualizations_json, evidence_json, request_id, sensor_count)
			VALUES
				('r-a', 100, 0, 100, '{}', 'UTC', 'overview', '', 'day', 'm', 'low', 'v', 3, 2, '{}', '[]', '[]', '{}', 'req-a', 1),
				('r-b', 200, 0, 100, '{}', 'UTC', 'overview', '', 'day', 'm', 'low', 'v', 3, 2, '{}', '[]', '[]', '{}', 'req-b', 1),
				('r-mix', 300, 0, 100, '{}', 'UTC', 'overview', '', 'day', 'm', 'low', 'v', 3, 2, '{}', '[]', '[]', '{}', 'req-m', 2);
			INSERT INTO analysis_report_sensors(report_id, mac, sensor_label) VALUES
				('r-a', 'A1', 'Hall'),
				('r-b', 'B_IN', 'Cabin Room'),
				('r-mix', 'A1', 'Hall'),
				('r-mix', 'B_IN', 'Cabin Room');
		`)
		a := boot(t, path, "secret")
		ctx := t.Context()

		gws, err := a.Gateways(ctx)
		check(t, err)
		if len(gws) != 2 || gws[0].ID != 1 || gws[0].Mac != "GW-A" || gws[1].ID != 2 || gws[1].Mac != "GW-B" {
			t.Fatalf("unexpected gateways: %+v", gws)
		}
		if gws[0].Site != "Shared Note" || gws[1].Site != "Shared Note" {
			t.Fatalf("expected site backfilled on both gateways: %+v", gws)
		}

		// GW-B must own the migrated energy config, meter data, forecast, and fitted model.
		cfgB, err := a.EnergyConfig(ctx, "GW-B")
		check(t, err)
		if !cfgB.Enabled || !cfgB.PublicVisible || cfgB.MarginC != 2.1 || cfgB.OutdoorSensor.String != "B_OUT" {
			t.Fatalf("GW-B did not receive migrated energy config: %+v", cfgB)
		}
		// Cross-gateway sensor A1 must have been stripped from GW-B's indoor_sensors while keeping B_IN.
		if !cfgB.IndoorSensors.Valid || cfgB.IndoorSensors.String != `["B_IN"]` {
			t.Fatalf("cross-gateway indoor_sensors should keep only GW-B sensor [\"B_IN\"], got %+v", cfgB.IndoorSensors)
		}
		statsB, err := a.MeterReadingsStats(ctx, "GW-B")
		check(t, err)
		if statsB.Count != 1 || statsB.TotalKwh != 4.5 {
			t.Fatalf("GW-B lost meter readings: %+v", statsB)
		}
		modelB, err := a.ActiveEnergyModel(ctx, "GW-B")
		check(t, err)
		if modelB.Kind != "fit" || modelB.UaKwPerK != 0.16 {
			t.Fatalf("GW-B lost fitted active model: %+v", modelB)
		}
		issuedB, err := a.ForecastIssued(ctx, "GW-B")
		check(t, err)
		if issuedB != 1699999000 {
			t.Fatalf("GW-B lost forecast: %d", issuedB)
		}

		// GW-A must receive an isolated default disabled config and its own active seed model.
		cfgA, err := a.EnergyConfig(ctx, "GW-A")
		check(t, err)
		if cfgA.Enabled || cfgA.PublicVisible {
			t.Fatalf("GW-A must start disabled and private: %+v", cfgA)
		}
		statsA, err := a.MeterReadingsStats(ctx, "GW-A")
		check(t, err)
		if statsA.Count != 0 {
			t.Fatalf("GW-A must not see GW-B meter readings: %+v", statsA)
		}
		modelA, err := a.ActiveEnergyModel(ctx, "GW-A")
		check(t, err)
		if modelA.Kind != "seed" || !modelA.Active {
			t.Fatalf("GW-A should have its own active seed model: %+v", modelA)
		}

		// Saved reports must be backfilled per gateway where unambiguous, blank when mixed.
		checkReportGw := func(id, want string) {
			t.Helper()
			var got string
			check(t, a.QueryRow("SELECT gateway FROM analysis_reports WHERE id=?", id).Scan(&got))
			if got != want {
				t.Fatalf("report %s: got gateway %q, want %q", id, got, want)
			}
		}
		checkReportGw("r-a", "GW-A")
		checkReportGw("r-b", "GW-B")
		checkReportGw("r-mix", "")

		// Deleting GW-A must never shift GW-B's persistent ID (stays 2).
		c, csrf := signIn(t, a)
		legacy := "/api/analysis/reports?legacy=true"
		call(t, a, "GET", legacy, "", 401, nil, "")
		call(t, a, "GET", legacy+"&gateway=1", "", 400, c, "")
		var archive struct{ Items []savedReportSummary }
		check(t, json.Unmarshal(call(t, a, "GET", legacy, "", 200, c, "").Body.Bytes(), &archive))
		if len(archive.Items) != 1 || archive.Items[0].ID != "r-mix" {
			t.Fatalf("unexpected legacy reports: %+v", archive)
		}
		call(t, a, "GET", "/api/analysis/reports/r-mix", "", 200, c, "")
		var adm struct{ Settings settings }
		check(t, json.Unmarshal(call(t, a, "GET", "/api/admin", "", 200, c, "").Body.Bytes(), &adm))
		adm.Settings.Gateways = []string{"GW-B"}
		call(t, a, "POST", "/api/admin/settings", settingsUpdate(t, a, adm.Settings), 200, c, csrf)
		call(t, a, "GET", "/api/analysis/reports/r-a", "", 404, c, "")
		call(t, a, "GET", "/api/analysis/reports/r-mix", "", 404, c, "")
		call(t, a, "GET", "/api/analysis/reports/r-b", "", 200, c, "")
		var remaining string
		check(t, a.QueryRow("SELECT group_concat(id) FROM analysis_reports").Scan(&remaining))
		if remaining != "r-b" {
			t.Fatalf("reports remaining after removal: %s", remaining)
		}
		gwsAfter, err := a.Gateways(ctx)
		check(t, err)
		if len(gwsAfter) != 1 || gwsAfter[0].ID != 2 || gwsAfter[0].Mac != "GW-B" {
			t.Fatalf("GW-B ID shifted after deleting GW-A: %+v", gwsAfter)
		}
	})
}

func TestMultiGatewayEnergyIsolationSecurityAndLifecycle(t *testing.T) {
	a := isolated(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, helsinkiLoc).Unix()
	a.nowFn = func() time.Time { return time.Unix(now, 0) }

	// Seed shared spot prices from fixture.
	elRaw, err := os.ReadFile("testdata/elering.json")
	check(t, err)
	elRows, err := parseEleringPrices(elRaw, "FI", now)
	check(t, err)
	check(t, a.saveSpotPricesTx(ctx, elRows))

	// Pair GW1 (Home) via packet, then add GW2 (Cabin) and GW3 (HiddenOnly) via settings.
	post(t, a, fmt.Sprintf(`{"data":{"gw_mac":"GW1","tags":{
		"H_OUT":{"id":"H_OUT","temperature":-10,"humidity":80,"pressure":101300,"timestamp":%[1]d},
		"H_IN":{"id":"H_IN","temperature":21,"humidity":40,"pressure":101300,"timestamp":%[1]d}
	}}}`, now-60), 200)

	c, csrf := signIn(t, a)
	var adm struct {
		Settings settings
		Gateways []gatewayStatus
	}
	loadAdmin := func() {
		t.Helper()
		check(t, json.Unmarshal(call(t, a, "GET", "/api/admin", "", 200, c, "").Body.Bytes(), &adm))
	}
	saveAdmin := func() {
		t.Helper()
		call(t, a, "POST", "/api/admin/settings", settingsUpdate(t, a, adm.Settings), 200, c, csrf)
	}
	loadAdmin()
	adm.Settings.Gateways = []string{"GW1", "GW2", "GW3"}
	adm.Settings.GatewayNames = map[string]string{"GW1": "Home", "GW2": "Cabin", "GW3": "Secret"}
	adm.Settings.GatewaySites = map[string]string{"GW1": "Main home", "GW2": "Lake cabin", "GW3": "Hidden shed"}
	saveAdmin()

	post(t, a, fmt.Sprintf(`{"data":{"gw_mac":"GW2","tags":{
		"C_OUT":{"id":"C_OUT","temperature":-20,"humidity":85,"pressure":101300,"timestamp":%[1]d},
		"C_IN":{"id":"C_IN","temperature":14,"humidity":45,"pressure":101300,"timestamp":%[1]d}
	}}}`, now-60), 200)
	post(t, a, fmt.Sprintf(`{"data":{"gw_mac":"GW3","tags":{
		"S_ONLY":{"id":"S_ONLY","temperature":5,"humidity":50,"pressure":101300,"timestamp":%[1]d}
	}}}`, now-60), 200)

	// Name sensors on both sites and hide S_ONLY on GW3.
	loadAdmin()
	names := map[string]string{"H_OUT": "Outside", "H_IN": "Living room", "C_OUT": "Piha", "C_IN": "Olohuone", "S_ONLY": "Secret"}
	for i := range adm.Settings.Sensors {
		mac := adm.Settings.Sensors[i].Mac
		adm.Settings.Sensors[i].Name = names[mac]
		if mac == "S_ONLY" {
			adm.Settings.Sensors[i].Hidden = true
		}
	}
	saveAdmin()
	loadAdmin()
	gwID := map[string]int64{}
	for _, g := range adm.Gateways {
		gwID[g.Mac] = g.ID
	}
	id1, id2, id3 := gwID["GW1"], gwID["GW2"], gwID["GW3"]

	// 1. Automatic sensor picking must stay strictly isolated per gateway.
	out1, in1, err := a.roleMACs(ctx, "GW1")
	check(t, err)
	out2, in2, err := a.roleMACs(ctx, "GW2")
	check(t, err)
	if strings.Join(out1, ",") != "H_OUT" || strings.Join(in1, ",") != "H_IN" {
		t.Fatalf("GW1 picks wrong: out=%v in=%v", out1, in1)
	}
	if strings.Join(out2, ",") != "C_OUT" || strings.Join(in2, ",") != "C_IN" {
		t.Fatalf("GW2 picks wrong: out=%v in=%v", out2, in2)
	}
	// Hiding H_OUT on GW1 must NOT promote C_OUT from GW2 into GW1!
	_, err = a.Exec("UPDATE sensors SET hidden=TRUE, pick='' WHERE mac='H_OUT'")
	check(t, err)
	_, err = a.refreshPicks(ctx)
	check(t, err)
	out1After, _, err := a.roleMACs(ctx, "GW1")
	check(t, err)
	if len(out1After) != 0 {
		t.Fatalf("GW2 outdoor sensor leaked into GW1: %v", out1After)
	}
	_, err = a.Exec("UPDATE sensors SET hidden=FALSE, pick='' WHERE mac='H_OUT'")
	check(t, err)
	_, err = a.refreshPicks(ctx)
	check(t, err)

	// 2. Reject cross-gateway manual sensor choices with 400.
	call(t, a, "POST", fmt.Sprintf("/api/admin/energy?gateway=%d", id1),
		`{"enabled":true,"public_visible":true,"area":"FI","price_source":"elering","forecast_source":"","vat_percent":25.5,"margin_c":0.5,"transfer_day_c":3.0,"tax_c":2.8,"comfort_floor":10,"frost_floor":5,"outdoor_sensor":"C_OUT"}`,
		400, c, csrf)
	call(t, a, "POST", fmt.Sprintf("/api/admin/energy?gateway=%d", id1),
		`{"enabled":true,"public_visible":true,"area":"FI","price_source":"elering","forecast_source":"","vat_percent":25.5,"margin_c":0.5,"transfer_day_c":3.0,"tax_c":2.8,"comfort_floor":10,"frost_floor":5,"indoor_sensors":["C_IN"]}`,
		400, c, csrf)

	// Configure distinct energy configs per gateway (GW1 public, GW2 private, GW3 public but hidden-only).
	call(t, a, "POST", fmt.Sprintf("/api/admin/energy?gateway=%d", id1),
		`{"enabled":true,"public_visible":true,"area":"FI","price_source":"elering","forecast_source":"","vat_percent":25.5,"margin_c":0.5,"transfer_day_c":3.0,"tax_c":2.8,"comfort_floor":10,"frost_floor":5}`,
		200, c, csrf)
	call(t, a, "POST", fmt.Sprintf("/api/admin/energy?gateway=%d", id2),
		`{"enabled":true,"public_visible":false,"area":"FI","price_source":"elering","forecast_source":"","vat_percent":25.5,"margin_c":2.5,"transfer_day_c":7.0,"tax_c":2.8,"comfort_floor":10,"frost_floor":5}`,
		200, c, csrf)
	call(t, a, "POST", fmt.Sprintf("/api/admin/energy?gateway=%d", id3),
		`{"enabled":true,"public_visible":true,"area":"FI","price_source":"elering","forecast_source":"","vat_percent":25.5,"margin_c":1.0,"transfer_day_c":4.0,"tax_c":2.8,"comfort_floor":10,"frost_floor":5}`,
		200, c, csrf)

	// 3. Public privacy: GW1 visible, GW2 private, GW3 hidden-only & unknown 9999 identical disabled snapshots.
	var pub1, pub2, pub3, pubUnknown energySnapshot
	check(t, json.Unmarshal(call(t, a, "GET", fmt.Sprintf("/api/energy?gateway=%d", id1), "", 200, nil, "").Body.Bytes(), &pub1))
	check(t, json.Unmarshal(call(t, a, "GET", fmt.Sprintf("/api/energy?gateway=%d", id2), "", 200, nil, "").Body.Bytes(), &pub2))
	check(t, json.Unmarshal(call(t, a, "GET", fmt.Sprintf("/api/energy?gateway=%d", id3), "", 200, nil, "").Body.Bytes(), &pub3))
	check(t, json.Unmarshal(call(t, a, "GET", "/api/energy?gateway=9999", "", 200, nil, "").Body.Bytes(), &pubUnknown))
	if !pub1.Enabled || pub1.Burn == nil || pub1.Burn.OutdoorTemp == nil || *pub1.Burn.OutdoorTemp != -10 {
		t.Fatalf("GW1 public snapshot wrong: %+v", pub1)
	}
	if pub2.Enabled || pub3.Enabled || pubUnknown.Enabled || pub3.PublicVisible {
		t.Fatalf("private/hidden/unknown gateways must return disabled snapshot: gw2=%+v gw3=%+v unk=%+v", pub2, pub3, pubUnknown)
	}
	// Admin sees 400 for unknown gateway ID, and sees distinct enabled snapshots for GW1 and GW2.
	call(t, a, "GET", "/api/energy?gateway=9999", "", 400, c, "")
	call(t, a, "GET", "/api/admin/energy?gateway=9999", "", 400, c, "")
	var adm1, adm2 energySnapshot
	check(t, json.Unmarshal(call(t, a, "GET", fmt.Sprintf("/api/energy?gateway=%d", id1), "", 200, c, "").Body.Bytes(), &adm1))
	check(t, json.Unmarshal(call(t, a, "GET", fmt.Sprintf("/api/energy?gateway=%d", id2), "", 200, c, "").Body.Bytes(), &adm2))
	if !adm2.Enabled || adm2.Burn == nil || adm2.Burn.OutdoorTemp == nil || *adm2.Burn.OutdoorTemp != -20 || *adm2.Burn.IndoorTemp != 14 {
		t.Fatalf("GW2 admin snapshot wrong: %+v", adm2)
	}
	if math.Abs(adm1.Prices[0].MarginC-0.5) > 1e-6 || math.Abs(adm2.Prices[0].MarginC-2.5) > 1e-6 {
		t.Fatalf("tariffs bled across gateways: gw1=%v gw2=%v", adm1.Prices[0].MarginC, adm2.Prices[0].MarginC)
	}

	// 4. Identical CSV (same timestamps & identical SHA-256) can be imported independently into GW1 and GW2!
	csvData := []byte("Alkuaika;Kulutus (kWh)\n5.1.2026 0:00;1.5\n5.1.2026 1:00;2.5\n")
	uploadMultipart(t, a, fmt.Sprintf("/api/admin/energy/import?gateway=%d", id1), "home.csv", csvData, 200, c, csrf)
	uploadMultipart(t, a, fmt.Sprintf("/api/admin/energy/import?gateway=%d", id2), "cabin.csv", csvData, 200, c, csrf)
	// Duplicate on the SAME gateway is still detected on dry_run.
	dupRes := uploadMultipart(t, a, fmt.Sprintf("/api/admin/energy/import?gateway=%d&dry_run=1", id1), "home.csv", csvData, 200, c, csrf)
	var dup meterImportResult
	check(t, json.Unmarshal(dupRes.Body.Bytes(), &dup))
	if !dup.DuplicateFile {
		t.Fatalf("expected duplicateFile on same gateway: %+v", dup)
	}

	// 5. Independent models & cross-gateway activation rejection (404).
	m2ID, err := a.InsertEnergyModel(ctx, db.InsertEnergyModelParams{
		Gateway:  "GW2",
		Created:  now,
		Kind:     "fit",
		BaseKw:   0.8,
		UaKwPerK: 0.31,
		Days:     sql.NullInt64{Int64: 30, Valid: true},
		Active:   false,
		Sensors:  "C_OUT|C_IN",
	})
	check(t, err)
	// Attempting to activate GW2's model on GW1 must fail with 404!
	call(t, a, "POST", fmt.Sprintf("/api/admin/energy/activate?gateway=%d", id1), fmt.Sprintf(`{"id":%d}`, m2ID), 404, c, csrf)
	// Activating GW2's model on GW2 succeeds without touching GW1's active seed model.
	call(t, a, "POST", fmt.Sprintf("/api/admin/energy/activate?gateway=%d", id2), fmt.Sprintf(`{"id":%d}`, m2ID), 200, c, csrf)
	act1, err := a.ActiveEnergyModel(ctx, "GW1")
	check(t, err)
	act2, err := a.ActiveEnergyModel(ctx, "GW2")
	check(t, err)
	if act1.Kind != "seed" || act2.ID != m2ID || !act2.Active {
		t.Fatalf("model activation leaked across gateways: gw1=%+v gw2=%+v", act1, act2)
	}
	// Verify adminEnergyGetHandler sensors list and sensorsChanged flag are strictly per-gateway.
	var ae1, ae2 adminEnergyResponse
	check(t, json.Unmarshal(call(t, a, "GET", fmt.Sprintf("/api/admin/energy?gateway=%d", id1), "", 200, c, "").Body.Bytes(), &ae1))
	check(t, json.Unmarshal(call(t, a, "GET", fmt.Sprintf("/api/admin/energy?gateway=%d", id2), "", 200, c, "").Body.Bytes(), &ae2))
	if len(ae1.Sensors) != 2 || len(ae2.Sensors) != 2 || ae1.Sensors[0].Mac[0] != 'H' || ae2.Sensors[0].Mac[0] != 'C' {
		t.Fatalf("admin/energy sensors bled across gateways: gw1=%+v gw2=%+v", ae1.Sensors, ae2.Sensors)
	}
	if ae1.SensorsChanged || ae2.SensorsChanged {
		t.Fatalf("unexpected initial sensorsChanged: gw1=%v gw2=%v", ae1.SensorsChanged, ae2.SensorsChanged)
	}
	// Changing GW2's manual sensors marks sensorsChanged only on GW2 (active fitted model), not GW1.
	call(t, a, "POST", fmt.Sprintf("/api/admin/energy?gateway=%d", id2),
		`{"enabled":true,"public_visible":false,"area":"FI","price_source":"elering","forecast_source":"","vat_percent":25.5,"margin_c":2.5,"transfer_day_c":7.0,"tax_c":2.8,"comfort_floor":10,"frost_floor":5,"outdoor_sensor":"C_OUT","indoor_sensors":[]}`,
		200, c, csrf)
	check(t, json.Unmarshal(call(t, a, "GET", fmt.Sprintf("/api/admin/energy?gateway=%d", id1), "", 200, c, "").Body.Bytes(), &ae1))
	check(t, json.Unmarshal(call(t, a, "GET", fmt.Sprintf("/api/admin/energy?gateway=%d", id2), "", 200, c, "").Body.Bytes(), &ae2))
	if ae1.SensorsChanged || !ae2.SensorsChanged {
		t.Fatalf("sensorsChanged should trigger only on GW2: gw1=%v gw2=%v", ae1.SensorsChanged, ae2.SensorsChanged)
	}
	// Verify joinedMeterHours and adminEnergyFitHandler stay scoped to each gateway's own meter readings and sensors.
	jan5UTC := time.Date(2026, 1, 4, 22, 0, 0, 0, time.UTC).Unix()
	for _, ts := range []int64{jan5UTC, jan5UTC + 1800, jan5UTC + 3600, jan5UTC + 5400, jan5UTC + 7200} {
		for _, r := range []struct {
			mac string
			t   float64
		}{{"H_OUT", -10}, {"H_IN", 21}, {"C_OUT", -20}, {"C_IN", 14}} {
			_, err = a.Exec("INSERT INTO readings(mac, stamp, measured, received, temperature, humidity, pressure) VALUES(?, ?, ?, ?, ?, 50, 101.3)", r.mac, ts, ts, ts, r.t)
			check(t, err)
		}
	}
	rows1, jmOut1, jmIn1, err := a.joinedMeterHours(ctx, "GW1")
	check(t, err)
	rows2, jmOut2, jmIn2, err := a.joinedMeterHours(ctx, "GW2")
	check(t, err)
	if len(rows1) != 2 || strings.Join(jmOut1, ",") != "H_OUT" || strings.Join(jmIn1, ",") != "H_IN" ||
		rows1[0].Tout != -10 || rows1[0].Tin != 21 || rows1[0].MissingIndoor ||
		len(rows2) != 2 || strings.Join(jmOut2, ",") != "C_OUT" || len(jmIn2) != 0 ||
		rows2[0].Tout != -20 || !rows2[0].MissingIndoor {
		t.Fatalf("joinedMeterHours leaked across gateways: gw1=(%d,%v,%v,%+v) gw2=(%d,%v,%v,%+v)", len(rows1), jmOut1, jmIn1, rows1, len(rows2), jmOut2, jmIn2, rows2)
	}
	var fitRes modelFitResult
	check(t, json.Unmarshal(call(t, a, "POST", fmt.Sprintf("/api/admin/energy/fit?gateway=%d", id1), "{}", 200, c, csrf).Body.Bytes(), &fitRes))
	if fitRes.OK {
		t.Fatalf("fit with only 2 hours should report insufficient data, got %+v", fitRes)
	}

	// 6. Sensor moving from GW1 to GW2 clears automatic pick AND manual reference in GW1's energy_config.
	call(t, a, "POST", fmt.Sprintf("/api/admin/energy?gateway=%d", id1),
		`{"enabled":true,"public_visible":true,"area":"FI","price_source":"elering","forecast_source":"","vat_percent":25.5,"margin_c":0.5,"transfer_day_c":3.0,"tax_c":2.8,"comfort_floor":10,"frost_floor":5,"outdoor_sensor":"H_OUT"}`,
		200, c, csrf)
	// Backdate gateway_seen beyond stale=600 (accept passes wall-clock time to ingest) so GW2 can claim H_OUT.
	_, err = a.Exec("UPDATE sensors SET gateway_seen = gateway_seen - 700 WHERE mac='H_OUT'")
	check(t, err)
	post(t, a, fmt.Sprintf(`{"data":{"gw_mac":"GW2","tags":{"H_OUT":{"id":"H_OUT","temperature":-18,"humidity":80,"pressure":101300,"timestamp":%d}}}}`, now-5), 200)
	movedSn, err := a.GetSensor(ctx, "H_OUT")
	check(t, err)
	if movedSn.Gateway != "GW2" || movedSn.Pick != "" {
		t.Fatalf("moved sensor should belong to GW2 with cleared pick: %+v", movedSn)
	}
	cfg1AfterMove, err := a.EnergyConfig(ctx, "GW1")
	check(t, err)
	if cfg1AfterMove.OutdoorSensor.Valid {
		t.Fatalf("GW1 energy_config kept stale manual outdoor_sensor after sensor moved: %+v", cfg1AfterMove.OutdoorSensor)
	}

	// 7. Deleting GW2 cleans up GW2's energy/meter/model rows without touching GW1.
	loadAdmin()
	hasEnergyByMac := map[string]bool{}
	for _, g := range adm.Gateways {
		hasEnergyByMac[g.Mac] = g.HasEnergyData
	}
	if !hasEnergyByMac["GW1"] || !hasEnergyByMac["GW2"] {
		t.Fatalf("expected hasEnergyData=true on GW1 and GW2: %+v", hasEnergyByMac)
	}
	adm.Settings.Gateways = []string{"GW1"}
	saveAdmin()
	if _, err := a.EnergyConfig(ctx, "GW2"); err != sql.ErrNoRows {
		t.Fatalf("GW2 energy_config not cleaned up: %v", err)
	}
	if st2, err := a.MeterReadingsStats(ctx, "GW2"); err != nil || st2.Count != 0 {
		t.Fatalf("GW2 meter readings not cleaned up: %+v %v", st2, err)
	}
	if models2, err := a.EnergyModels(ctx, "GW2"); err != nil || len(models2) != 0 {
		t.Fatalf("GW2 models not cleaned up: %+v %v", models2, err)
	}
	if st1, err := a.MeterReadingsStats(ctx, "GW1"); err != nil || st1.Count != 2 {
		t.Fatalf("deleting GW2 affected GW1 meter readings: %+v %v", st1, err)
	}
}

func TestMultiGatewayAnalysisIsolation(t *testing.T) {
	a := isolated(t)
	a.apiKey = "test-key"
	now := time.Now().Unix()
	post(t, a, fmt.Sprintf(`{"data":{"gw_mac":"GW1","tags":{"H1":{"id":"H1","temperature":21.5,"humidity":42,"pressure":101300,"timestamp":%d}}}}`, now-30), 200)
	c, csrf := signIn(t, a)
	var adm struct {
		Settings settings
		Gateways []gatewayStatus
	}
	check(t, json.Unmarshal(call(t, a, "GET", "/api/admin", "", 200, c, "").Body.Bytes(), &adm))
	adm.Settings.Gateways = []string{"GW1", "GW2"}
	adm.Settings.GatewayNames = map[string]string{"GW1": "Home", "GW2": "Cabin"}
	adm.Settings.GatewaySites = map[string]string{"GW1": "Brick townhouse in Helsinki", "GW2": "Log cabin in Lapland"}
	raw, _ := json.Marshal(adm.Settings)
	call(t, a, "POST", "/api/admin/settings", string(raw), 200, c, csrf)

	post(t, a, fmt.Sprintf(`{"data":{"gw_mac":"GW2","tags":{"C1":{"id":"C1","temperature":11.0,"humidity":55,"pressure":101200,"timestamp":%d}}}}`, now-30), 200)
	check(t, json.Unmarshal(call(t, a, "GET", "/api/admin", "", 200, c, "").Body.Bytes(), &adm))
	gwID := map[string]int64{}
	for _, g := range adm.Gateways {
		gwID[g.Mac] = g.ID
	}

	// Preview scopes sensors strictly to requested gateway and rejects cross-gateway sensor MACs.
	var prev1, prev2 struct{ Sensors []sensorRef }
	check(t, json.Unmarshal(call(t, a, "POST", "/api/analyze/preview", fmt.Sprintf(`{"window":"day","gateway":%d}`, gwID["GW1"]), 200, c, csrf).Body.Bytes(), &prev1))
	check(t, json.Unmarshal(call(t, a, "POST", "/api/analyze/preview", fmt.Sprintf(`{"window":"day","gateway":%d}`, gwID["GW2"]), 200, c, csrf).Body.Bytes(), &prev2))
	if len(prev1.Sensors) != 1 || prev1.Sensors[0].Mac != "H1" || len(prev2.Sensors) != 1 || prev2.Sensors[0].Mac != "C1" {
		t.Fatalf("preview leaked sensors across gateways: gw1=%+v gw2=%+v", prev1.Sensors, prev2.Sensors)
	}
	call(t, a, "POST", "/api/analyze/preview", fmt.Sprintf(`{"window":"day","gateway":%d,"sensors":["C1"]}`, gwID["GW1"]), 400, c, csrf)

	// Running analysis uses per-gateway gateways.site and persists reports scoped to each gateway.
	var seenInputs []string
	a.client.Transport = stub(func(req *http.Request) (*http.Response, error) {
		var body struct{ Input string }
		check(t, json.NewDecoder(req.Body).Decode(&body))
		seenInputs = append(seenInputs, body.Input)
		return analysisResponse(t, "completed", `{"analysis":"Steady","findings":[],"quality":"Good."}`), nil
	})
	call(t, a, "POST", "/analyze?window=day&gateway="+strconv.FormatInt(gwID["GW1"], 10), "", 200, c, csrf)
	call(t, a, "POST", "/analyze?window=day&gateway="+strconv.FormatInt(gwID["GW2"], 10), "", 200, c, csrf)
	if len(seenInputs) != 2 ||
		!strings.Contains(seenInputs[0], "Brick townhouse in Helsinki") || strings.Contains(seenInputs[0], "Log cabin in Lapland") || strings.Contains(seenInputs[0], "C1") ||
		!strings.Contains(seenInputs[1], "Log cabin in Lapland") || strings.Contains(seenInputs[1], "Brick townhouse in Helsinki") || strings.Contains(seenInputs[1], "H1") {
		t.Fatalf("site context or sensors leaked between gateway analyses: %+v", seenInputs)
	}

	// Saved report history filters strictly by gateway.
	var list1, list2 struct {
		Items []savedReportSummary
		Total int64
	}
	check(t, json.Unmarshal(call(t, a, "GET", "/api/analysis/reports?gateway="+strconv.FormatInt(gwID["GW1"], 10), "", 200, c, "").Body.Bytes(), &list1))
	check(t, json.Unmarshal(call(t, a, "GET", "/api/analysis/reports?gateway="+strconv.FormatInt(gwID["GW2"], 10), "", 200, c, "").Body.Bytes(), &list2))
	if list1.Total != 1 || len(list1.Items) != 1 || list1.Items[0].Sensors[0] != "H1" ||
		list2.Total != 1 || len(list2.Items) != 1 || list2.Items[0].Sensors[0] != "C1" {
		t.Fatalf("report history bled across gateways: gw1=%+v gw2=%+v", list1, list2)
	}

	// Visualization scopes sensors by gateway and rejects cross-gateway sensor MACs.
	var viz1 vizResponse
	check(t, json.Unmarshal(call(t, a, "POST", "/api/analyze/visualization",
		fmt.Sprintf(`{"type":"timeseries","metric":"temperature","start":%d,"end":%d,"gateway":%d}`, now-3600, now, gwID["GW1"]),
		200, c, "").Body.Bytes(), &viz1))
	if len(viz1.Sensors) != 1 || viz1.Sensors[0].Mac != "H1" {
		t.Fatalf("visualization leaked sensors: %+v", viz1.Sensors)
	}
	call(t, a, "POST", "/api/analyze/visualization",
		fmt.Sprintf(`{"type":"timeseries","metric":"temperature","start":%d,"end":%d,"gateway":%d,"sensors":["C1"]}`, now-3600, now, gwID["GW1"]),
		400, c, "")
}
