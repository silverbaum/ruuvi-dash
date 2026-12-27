// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/silverbaum/ruuvi-dash/internal/db"
)

func TestFixedPriceContractNeedsNoFeed(t *testing.T) {
	a := isolated(t)
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, helsinkiLoc).Unix()
	a.nowFn = func() time.Time { return time.Unix(now, 0) }
	post(t, a, fmt.Sprintf(`{"data":{"gw_mac":"GW","tags":{
		"OUT":{"id":"OUT","temperature":-10,"humidity":80,"pressure":101325,"timestamp":%[1]d},
		"IN":{"id":"IN","temperature":21,"humidity":45,"pressure":101325,"timestamp":%[1]d}}}}`, now-60), 200)
	if _, err := a.Exec("UPDATE sensors SET pick=CASE mac WHEN 'OUT' THEN 'outdoor' WHEN 'IN' THEN 'indoor' END"); err != nil {
		t.Fatal(err)
	}

	var requests atomic.Int32
	a.energyClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		requests.Add(1)
		return makeHTTPResponse(500, "unexpected feed request"), nil
	})}
	c, csrf := signIn(t, a)
	call(t, a, "POST", "/api/admin/energy", `{"enabled":true,"public_visible":true,"area":"FI","price_source":"fixed","fixed_price_c":9.5,"forecast_source":"","vat_percent":25.5,"margin_c":99,"transfer_day_c":99,"tax_c":99,"comfort_floor":10,"frost_floor":5}`, 200, c, csrf)

	var admin adminEnergyResponse
	check(t, json.Unmarshal(call(t, a, "GET", "/api/admin/energy", "", 200, c, "").Body.Bytes(), &admin))
	if admin.Config.PriceSource != "fixed" || admin.Config.FixedPriceC == nil || *admin.Config.FixedPriceC != 9.5 {
		t.Fatalf("unexpected fixed config: %+v", admin.Config)
	}
	if admin.PriceFeedError != "" {
		t.Fatalf("fixed price should not show a feed error: %q", admin.PriceFeedError)
	}

	a.pollEnergyOnce(t.Context())
	if requests.Load() != 0 {
		t.Fatalf("fixed price must not poll a spot feed, got %d requests", requests.Load())
	}

	var snap energySnapshot
	check(t, json.Unmarshal(call(t, a, "GET", "/api/energy", "", 200, nil, "").Body.Bytes(), &snap))
	if snap.PriceSource != "fixed" || snap.Burn == nil || snap.Burn.PriceNowC == nil || *snap.Burn.PriceNowC != 9.5 {
		t.Fatalf("unexpected fixed snapshot: %+v", snap)
	}
	if snap.Burn.Status != "ready" || snap.Burn.OutdoorTemp == nil || *snap.Burn.OutdoorTemp != -10 || snap.Burn.IndoorTemp == nil || *snap.Burn.IndoorTemp != 21 {
		t.Fatalf("fixed snapshot did not calculate with sensors: %+v", snap.Burn)
	}
	if snap.Burn.NowEurPerHour == nil || snap.Timing == nil || !snap.Timing.FlatDay || snap.Timing.Peaks == nil || len(snap.Timing.Peaks) != 0 {
		t.Fatalf("fixed timing should be flat: %+v", snap.Timing)
	}
	if len(snap.Prices) != 192 {
		t.Fatalf("expected 48 hours of fixed slots, got %d", len(snap.Prices))
	}
	for i, slot := range snap.Prices {
		if slot.Source != "fixed" || slot.AllInC != 9.5 || slot.SpotInclC != 9.5 || slot.MarginC != 0 || slot.TransferC != 0 || slot.TaxC != 0 {
			t.Fatalf("slot %d not fixed: %+v", i, slot)
		}
	}

	// Editing the fixed price without resending the source keeps the fixed mode.
	call(t, a, "POST", "/api/admin/energy", `{"enabled":true,"public_visible":true,"area":"FI","fixed_price_c":8.25,"forecast_source":"","vat_percent":25.5,"margin_c":99,"transfer_day_c":99,"tax_c":99,"comfort_floor":10,"frost_floor":5}`, 200, c, csrf)
	check(t, json.Unmarshal(call(t, a, "GET", "/api/admin/energy", "", 200, c, "").Body.Bytes(), &admin))
	if admin.Config.PriceSource != "fixed" || admin.Config.FixedPriceC == nil || *admin.Config.FixedPriceC != 8.25 {
		t.Fatalf("fixed price edit lost: %+v", admin.Config)
	}
	call(t, a, "POST", "/api/admin/energy", `{"enabled":true,"public_visible":true,"area":"FI","price_source":"fixed","forecast_source":"","vat_percent":25.5,"margin_c":99,"transfer_day_c":99,"tax_c":99,"comfort_floor":10,"frost_floor":5}`, 200, c, csrf)
	check(t, json.Unmarshal(call(t, a, "GET", "/api/admin/energy", "", 200, c, "").Body.Bytes(), &admin))
	if admin.Config.PriceSource != "fixed" || admin.Config.FixedPriceC == nil || *admin.Config.FixedPriceC != 8.25 {
		t.Fatalf("fixed price changed when omitted: %+v", admin.Config)
	}

	cfg := db.EnergyConfig{FixedPriceC: sql.NullFloat64{Float64: 9.5, Valid: true}, VatPercent: 25.5, MarginC: 1, TransferDayC: 2, TaxC: 3}
	bd := computePriceBreakdown(now, 100, cfg)
	if math.Abs(bd.AllInC-9.5) > 1e-9 || bd.MarginC != 0 || bd.TransferC != 0 || bd.TaxC != 0 {
		t.Fatalf("fixed breakdown included spot charges: %+v", bd)
	}
	prices := []db.SpotPrice{{Area: "FI", Start: 0, End: 3600, EurMwh: 100, Source: "elering"}}
	quarters := meterQuarters(db.MeterReading{Start: 0, End: 3600, Kwh: 2, SpotC: sql.NullFloat64{Float64: 3, Valid: true}}, prices, cfg)
	if len(quarters) != 4 {
		t.Fatalf("expected 4 quarters, got %d", len(quarters))
	}
	for _, q := range quarters {
		if !q.priced || q.allC != 9.5 || q.spotC != 9.5 {
			t.Fatalf("meter quarter did not use fixed price: %+v", q)
		}
	}
	if c, ok := intervalAllInC(prices, 0, 3600, cfg); !ok || c != 9.5 {
		t.Fatalf("interval did not use fixed price: %v %v", c, ok)
	}
	if p, basis := expectedPrice(cfg, &burnRate{}, prices, nil, time.Unix(now, 0)); p == nil || *p != 9.5 || basis != "fixed price" {
		t.Fatalf("expected fixed price basis, got %v %q", p, basis)
	}
}

func TestFixedPriceIsPerSiteAndValidation(t *testing.T) {
	a := isolated(t)
	now := time.Now().Unix()
	post(t, a, fmt.Sprintf(`{"data":{"gw_mac":"HOME","tags":{"H":{"id":"H","temperature":20,"humidity":45,"pressure":101325,"timestamp":%d}}}}`, now-10), 200)
	c, csrf := signIn(t, a)
	changeSites(t, a, func(s *settings) { s.Gateways = []string{"HOME", "CABIN"} })
	post(t, a, fmt.Sprintf(`{"data":{"gw_mac":"CABIN","tags":{"C":{"id":"C","temperature":20,"humidity":45,"pressure":101325,"timestamp":%d}}}}`, now-10), 200)

	home, err := a.GatewayByMac(t.Context(), "HOME")
	check(t, err)
	cabin, err := a.GatewayByMac(t.Context(), "CABIN")
	check(t, err)
	base := `"enabled":true,"public_visible":true,"area":"FI","forecast_source":"","vat_percent":25.5,"margin_c":0,"transfer_day_c":0,"tax_c":0,"comfort_floor":10,"frost_floor":5`
	save := func(gateway int64, extra string, status int) {
		t.Helper()
		call(t, a, "POST", fmt.Sprintf("/api/admin/energy?gateway=%d", gateway), `{`+base+extra+`}`, status, c, csrf)
	}

	save(home.ID, `,"price_source":"fixed"`, 400)
	save(home.ID, `,"price_source":"fixed","fixed_price_c":-1`, 400)
	save(home.ID, `,"price_source":"fixed","fixed_price_c":1001`, 400)
	save(home.ID, `,"fixed_price_c":9.5`, 400)
	save(home.ID, `,"price_source":"fixed","fixed_price_c":9.5`, 200)
	save(cabin.ID, `,"price_source":"porssisahko"`, 200)

	var homeAdmin, cabinAdmin adminEnergyResponse
	check(t, json.Unmarshal(call(t, a, "GET", fmt.Sprintf("/api/admin/energy?gateway=%d", home.ID), "", 200, c, "").Body.Bytes(), &homeAdmin))
	check(t, json.Unmarshal(call(t, a, "GET", fmt.Sprintf("/api/admin/energy?gateway=%d", cabin.ID), "", 200, c, "").Body.Bytes(), &cabinAdmin))
	if homeAdmin.Config.PriceSource != "fixed" || homeAdmin.Config.FixedPriceC == nil || *homeAdmin.Config.FixedPriceC != 9.5 {
		t.Fatalf("home should stay fixed: %+v", homeAdmin.Config)
	}
	if cabinAdmin.Config.PriceSource != "porssisahko" || cabinAdmin.Config.FixedPriceC != nil {
		t.Fatalf("cabin should use shared spot source: %+v", cabinAdmin.Config)
	}
	source, err := a.AreaPriceSource(t.Context(), "FI")
	check(t, err)
	if source != "porssisahko" {
		t.Fatalf("shared source changed to %q", source)
	}

	// Switching back to a spot feed clears the site's fixed price.
	save(home.ID, `,"price_source":"elering"`, 200)
	homeCfg, err := a.EnergyConfig(t.Context(), "HOME")
	check(t, err)
	if homeCfg.FixedPriceC.Valid {
		t.Fatalf("fixed price remained after switching to spot: %+v", homeCfg.FixedPriceC)
	}
	source, err = a.AreaPriceSource(t.Context(), "FI")
	check(t, err)
	if source != "elering" {
		t.Fatalf("shared source not updated: %q", source)
	}
}

func TestPublicDisabledSnapshotUsesSharedPriceSource(t *testing.T) {
	a := isolated(t)
	now := time.Now().Unix()
	post(t, a, fmt.Sprintf(`{"data":{"gw_mac":"GW","tags":{"S":{"id":"S","temperature":20,"humidity":45,"pressure":101325,"timestamp":%d}}}}`, now-10), 200)
	c, csrf := signIn(t, a)
	call(t, a, "POST", "/api/admin/energy", `{"enabled":true,"public_visible":false,"area":"FI","price_source":"fixed","fixed_price_c":9.5,"forecast_source":"","vat_percent":25.5,"margin_c":0,"transfer_day_c":0,"tax_c":0,"comfort_floor":10,"frost_floor":5}`, 200, c, csrf)
	if _, err := a.Exec("UPDATE price_feeds SET price_source='porssisahko' WHERE area='FI'"); err != nil {
		t.Fatal(err)
	}
	var snap energySnapshot
	for _, path := range []string{"/api/energy", "/api/energy?gateway=1", "/api/energy?gateway=999"} {
		check(t, json.Unmarshal(call(t, a, "GET", path, "", 200, nil, "").Body.Bytes(), &snap))
		if snap.Enabled || snap.PriceSource != "porssisahko" {
			t.Fatalf("%s leaked a fixed or wrong source: %+v", path, snap)
		}
	}
	// The signed-in admin still sees the site's fixed source even while private.
	check(t, json.Unmarshal(call(t, a, "GET", "/api/energy?gateway=1", "", 200, c, "").Body.Bytes(), &snap))
	if !snap.Enabled || snap.PriceSource != "fixed" {
		t.Fatalf("admin fixed snapshot wrong: %+v", snap)
	}
}

func TestQuarantinedSensorReappearsOnReport(t *testing.T) {
	path := seedV15Database(t, `
		INSERT INTO gateways(mac) VALUES ('A');
		INSERT INTO sensors(mac, gateway, hidden, pick) VALUES
			('LOST', 'REMOVED', FALSE, 'outdoor'),
			('OLD_HIDDEN', 'REMOVED', TRUE, 'indoor'),
			('UNHIDDEN', 'REMOVED', TRUE, 'outdoor'),
			('MANUAL', 'A', TRUE, 'indoor');
		INSERT INTO readings(mac, measured, received, temperature, humidity, pressure) VALUES
			('LOST', 100, 100, 20, 45, 101),
			('OLD_HIDDEN', 100, 100, 20, 45, 101),
			('UNHIDDEN', 100, 100, 20, 45, 101),
			('MANUAL', 100, 100, 21, 45, 101);
	`)
	a := boot(t, path, "secret")
	var count int
	check(t, a.QueryRow("SELECT count(*) FROM quarantined_sensors WHERE mac='LOST'").Scan(&count))
	if count != 1 {
		t.Fatalf("LOST was not quarantined: %d", count)
	}
	check(t, a.QueryRow("SELECT count(*) FROM quarantined_sensors WHERE mac='MANUAL'").Scan(&count))
	if count != 0 {
		t.Fatalf("manual hidden sensor was quarantined: %d", count)
	}
	changeSites(t, a, func(s *settings) {
		for i := range s.Sensors {
			if s.Sensors[i].Mac == "UNHIDDEN" {
				s.Sensors[i].Hidden = false
			}
		}
	})
	now := time.Now().Unix()
	post(t, a, fmt.Sprintf(`{"data":{"gw_mac":"A","tags":{
		"LOST":{"id":"LOST","temperature":22,"humidity":45,"pressure":101325,"timestamp":%[1]d},
		"OLD_HIDDEN":{"id":"OLD_HIDDEN","temperature":22,"humidity":45,"pressure":101325,"timestamp":%[1]d},
		"UNHIDDEN":{"id":"UNHIDDEN","temperature":22,"humidity":45,"pressure":101325,"timestamp":%[1]d},
		"MANUAL":{"id":"MANUAL","temperature":21,"humidity":45,"pressure":101325,"timestamp":%[1]d}}}}`, now-10), 200)
	lost, err := a.GetSensor(t.Context(), "LOST")
	check(t, err)
	if lost.Hidden || lost.Gateway != "A" || lost.Ownership == "" {
		t.Fatalf("quarantined sensor not restored: %+v", lost)
	}
	oldHidden, err := a.GetSensor(t.Context(), "OLD_HIDDEN")
	check(t, err)
	if !oldHidden.Hidden || oldHidden.Gateway != "A" {
		t.Fatalf("previously hidden orphan became visible: %+v", oldHidden)
	}
	unhidden, err := a.GetSensor(t.Context(), "UNHIDDEN")
	check(t, err)
	if unhidden.Hidden || unhidden.Gateway != "A" {
		t.Fatalf("admin-unhidden sensor was not shown: %+v", unhidden)
	}
	manual, err := a.GetSensor(t.Context(), "MANUAL")
	check(t, err)
	if !manual.Hidden || manual.Gateway != "A" {
		t.Fatalf("manual hidden sensor changed: %+v", manual)
	}
	check(t, a.QueryRow("SELECT count(*) FROM quarantined_sensors").Scan(&count))
	if count != 0 {
		t.Fatalf("quarantine markers were not released: %d", count)
	}
	overview := call(t, a, "GET", "/api/overview", "", 200, nil, "").Body.String()
	if !strings.Contains(overview, `"mac":"LOST"`) || !strings.Contains(overview, `"mac":"UNHIDDEN"`) ||
		strings.Contains(overview, `"mac":"OLD_HIDDEN"`) || strings.Contains(overview, `"mac":"MANUAL"`) {
		t.Fatalf("unexpected public overview: %s", overview)
	}
}
