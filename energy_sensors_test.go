// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNameKind(t *testing.T) {
	for name, want := range map[string]string{
		"Olohuone": pickIndoor, "Master Bedroom": pickIndoor, "Ulkona pohjoisessa": pickOutdoor, "Backyard": pickOutdoor,
		"Keittiön jääkaappi": pickOther, "Garage": pickOther, "Kasvihuone": pickOther, "Balcony": nameSheltered,
		"Balcony door": "", "Terassin ovi": "", "Ulko-ovi": "", "Kitchen window": "", "Tag 3": "", "": "",
	} {
		if got := nameKind(name); got != want {
			t.Errorf("%q: got %q, want %q", name, got, want)
		}
	}
}

// syntheticHours returns 30 days of hourly means in weather that averages mean °C.
func syntheticHours(now int64, mean float64) map[string]map[int64]float64 {
	out := map[string]map[int64]float64{}
	for _, k := range []string{"outdoor", "room", "fridge", "garage", "balcony"} {
		out[k] = map[int64]float64{}
	}
	slow := mean
	for h := now - pickWindow; h < now; h += 3600 {
		day := float64(h) / 86400
		weather := mean + 5*math.Sin(day*2*math.Pi/6) + 2*math.Sin(day*2*math.Pi)
		slow += (weather - slow) / 30
		out["outdoor"][h] = weather + 0.4
		out["room"][h] = 21 + 0.4*math.Sin(day*2*math.Pi)
		out["fridge"][h] = 4.5 + 0.3*math.Sin(day*40)
		out["garage"][h] = slow + 0.15*(20-slow)
		out["balcony"][h] = weather + 0.2*(20-weather) + 2
	}
	return out
}

func TestGuessPicks(t *testing.T) {
	now := int64(1_800_000_000) / 86400 * 86400
	winter, summer := syntheticHours(now, -4), syntheticHours(now, 17)
	station := func(h map[string]map[int64]float64) map[int64]float64 {
		s := map[int64]float64{}
		for k, v := range h["outdoor"] {
			s[k] = v - 0.4
		}
		return s
	}
	c := func(mac, name string, hours map[int64]float64) pickCandidate {
		return pickCandidate{mac: mac, name: name, hours: hours}
	}
	saved := func(p pickCandidate, pick string) pickCandidate { p.pick = pick; return p }
	last := func(before, after map[int64]float64) map[int64]float64 {
		h := maps.Clone(before)
		for k, v := range after {
			if k >= now-pickRecent {
				h[k] = v
			}
		}
		return h
	}
	// days keeps the readings from some of the 30 days, the oldest first.
	days := func(h map[int64]float64, from, to int64) map[int64]float64 {
		out := map[int64]float64{}
		for k, v := range h {
			if d := (k - (now - pickWindow)) / 86400; d >= from && d < to {
				out[k] = v
			}
		}
		return out
	}
	flat := func(v float64) map[int64]float64 {
		h := map[int64]float64{}
		for k := now - pickWindow; k < now; k += 3600 {
			h[k] = v
		}
		return h
	}
	first := func(v float64) map[int64]float64 { return map[int64]float64{now - 3600: v} }
	for name, tc := range map[string]struct {
		in      []pickCandidate
		station map[int64]float64
		want    string
	}{
		"clear names need one reading":         {[]pickCandidate{c("a", "Ulkona", first(-9)), c("b", "Olohuone", first(20)), c("c", "Jääkaappi", first(5))}, nil, "outdoor indoor other"},
		"unnamed with a station in winter":     {[]pickCandidate{c("a", "", winter["outdoor"]), c("b", "", winter["room"]), c("c", "", winter["fridge"]), c("d", "", winter["garage"])}, station(winter), "outdoor indoor other other"},
		"unnamed without a station":            {[]pickCandidate{c("a", "", winter["outdoor"]), c("b", "", winter["room"])}, nil, "? ?"},
		"unnamed garage in summer":             {[]pickCandidate{c("a", "", summer["garage"]), c("b", "", summer["room"])}, station(summer), "? ?"},
		"misleading names":                     {[]pickCandidate{c("a", "Outside", winter["room"]), c("b", "Kitchen", winter["fridge"]), c("c", "Balcony door", winter["room"])}, station(winter), "? ? indoor"},
		"glazed balcony":                       {[]pickCandidate{c("a", "Balcony", winter["balcony"]), c("b", "Bedroom", winter["room"])}, station(winter), "? indoor"},
		"one outdoor sensor":                   {[]pickCandidate{c("a", "Outside", winter["garage"]), c("b", "Outside north", winter["outdoor"])}, station(winter), "other outdoor"},
		"saved picks stay":                     {[]pickCandidate{saved(c("a", "", summer["outdoor"]), pickOutdoor), saved(c("b", "", summer["room"]), pickIndoor)}, nil, "outdoor indoor"},
		"an outdoor sensor brought inside":     {[]pickCandidate{saved(c("a", "Outside", last(winter["outdoor"], winter["room"])), pickOutdoor), saved(c("b", "Bedroom", winter["room"]), pickIndoor)}, station(winter), "? indoor"},
		"the spare takes over":                 {[]pickCandidate{saved(c("a", "Outside", last(winter["outdoor"], winter["room"])), pickOutdoor), saved(c("b", "Yard", winter["outdoor"]), pickOther)}, nil, "other outdoor"},
		"an indoor sensor taken outside":       {[]pickCandidate{saved(c("b", "Tag", last(winter["room"], winter["outdoor"])), pickIndoor)}, nil, "?"},
		"an empty home at 6 °C keeps its pick": {[]pickCandidate{saved(c("b", "Bedroom", last(winter["room"], map[int64]float64{now - 3600: 6})), pickIndoor)}, nil, "indoor"},
		"a live spare replaces a silent one":   {[]pickCandidate{saved(c("a", "Piha", nil), pickOutdoor), saved(c("b", "Yard", first(-5)), pickOther)}, nil, "other outdoor"},
		"a silent one stays without a spare":   {[]pickCandidate{saved(c("a", "Piha", nil), pickOutdoor), saved(c("b", "Fridge", first(4)), pickOther)}, nil, "outdoor other"},
		"a silent spare replaces nothing":      {[]pickCandidate{saved(c("a", "Piha", days(winter["outdoor"], 0, 26)), pickOutdoor), saved(c("b", "Yard", days(winter["outdoor"], 0, 25)), pickOther)}, nil, "outdoor other"},
		"a short silence changes nothing":      {[]pickCandidate{saved(c("a", "Piha", days(winter["outdoor"], 0, 28)), pickOutdoor), saved(c("b", "Yard", winter["outdoor"]), pickOther)}, nil, "outdoor other"},
		"a live one is picked first":           {[]pickCandidate{c("a", "Piha", days(winter["outdoor"], 0, 20)), c("b", "Yard", winter["garage"])}, nil, "other outdoor"},
		"cold days before the sensor came":     {[]pickCandidate{c("a", "", days(flat(21), 23, 30))}, days(flat(-5), 9, 16), "?"},
		"four shared cold days":                {[]pickCandidate{c("a", "", days(flat(21), 12, 30))}, days(flat(-5), 6, 16), "?"},
		"five shared cold days":                {[]pickCandidate{c("a", "", days(flat(21), 11, 30))}, days(flat(-5), 6, 16), "indoor"},
		"warm days then five cold ones":        {[]pickCandidate{c("a", "", last(flat(21), flat(9)))}, days(flat(-5), 26, 30), "?"},
	} {
		got := guessPicks(tc.in, tc.station, now)
		var parts []string
		for _, s := range tc.in {
			p := got[s.mac]
			if p == "" {
				p = "?"
			}
			parts = append(parts, p)
		}
		if s := strings.Join(parts, " "); s != tc.want {
			t.Errorf("%s: got %s, want %s", name, s, tc.want)
		}
	}
}

func TestAutomaticSensorsEndToEnd(t *testing.T) {
	a := isolated(t)
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, helsinkiLoc).Unix()
	a.nowFn = func() time.Time { return time.Unix(now, 0) }
	post(t, a, fmt.Sprintf(`{"data":{"gw_mac":"GW","tags":{
		"A":{"id":"A","temperature":-12,"humidity":80,"pressure":101300,"timestamp":%[1]d},
		"B":{"id":"B","temperature":20,"humidity":40,"pressure":101300,"timestamp":%[1]d},
		"C":{"id":"C","temperature":5,"humidity":40,"pressure":101300,"timestamp":%[1]d}}}}`, now-60), 200)
	c, csrf := signIn(t, a)
	var adm struct{ Settings settings }
	edit := func(change func(*sensorConfig)) {
		t.Helper()
		check(t, json.Unmarshal(call(t, a, "GET", "/api/admin", "", 200, c, "").Body.Bytes(), &adm))
		for i := range adm.Settings.Sensors {
			change(&adm.Settings.Sensors[i])
		}
		raw, _ := json.Marshal(adm.Settings)
		call(t, a, "POST", "/api/admin/settings", string(raw), 200, c, csrf)
	}
	want := func(outdoor, indoor string) {
		t.Helper()
		out, in, err := a.roleMACs(t.Context(), "GW")
		check(t, err)
		if strings.Join(out, ",") != outdoor || strings.Join(in, ",") != indoor {
			t.Fatalf("got %v and %v, want %s and %s", out, in, outdoor, indoor)
		}
	}
	want("", "")
	names := map[string]string{"A": "Piha", "B": "Keittiö", "C": "Jääkaappi"}
	edit(func(s *sensorConfig) { s.Name = names[s.Mac] })
	want("A", "B")

	energy := func(choice string) {
		t.Helper()
		call(t, a, "POST", "/api/admin/energy", `{"enabled":true,"public_visible":true,"area":"FI","price_source":"elering","forecast_source":"","vat_percent":25.5,"margin_c":0,"transfer_day_c":0,"tax_c":0,"comfort_floor":10,"frost_floor":5`+choice+`}`, 200, c, csrf)
	}
	energy(`,"indoor_sensors":["C"]`)
	want("A", "C")
	energy(`,"indoor_sensors":null`)
	want("A", "B")

	// Hiding an automatic pick drops it, so nothing hidden is used.
	edit(func(s *sensorConfig) { s.Hidden = s.Mac == "A" })
	want("", "B")
	edit(func(s *sensorConfig) { s.Hidden = false })
	want("A", "B")
	edit(func(s *sensorConfig) {
		if s.Mac == "A" {
			s.Name = "Pakastin"
		}
	})
	want("", "B")
	if body := call(t, a, "GET", "/api/overview", "", 200, nil, "").Body.String(); strings.Contains(body, `"pick"`) || strings.Contains(body, `"role"`) {
		t.Fatalf("picks must stay private: %s", body)
	}

	// Forgetting a chosen sensor returns the choice to automatic.
	energy(`,"outdoor_sensor":"C","indoor_sensors":["A"]`)
	_, err := a.Exec("DELETE FROM readings WHERE mac IN ('A','C')")
	check(t, err)
	for _, mac := range []string{"A", "C"} {
		call(t, a, "POST", "/api/admin/forget", `{"mac":"`+mac+`"}`, 200, c, csrf)
	}
	cfg, err := a.EnergyConfig(t.Context(), "GW")
	check(t, err)
	if cfg.OutdoorSensor.Valid || cfg.IndoorSensors.Valid {
		t.Fatalf("forgotten sensors are still chosen: %+v", cfg)
	}
}

// Two outdoor sensors: the spare steps in when the picked one goes away.
func TestSpareOutdoorSensorTakesOver(t *testing.T) {
	for name, change := range map[string]string{
		"hidden":    "UPDATE sensors SET hidden=TRUE, pick='' WHERE mac='A'",
		"renamed":   "UPDATE sensors SET name='Pakastin', pick='' WHERE mac='A'",
		"forgotten": "DELETE FROM readings WHERE mac='A'; DELETE FROM sensors WHERE mac='A'",
	} {
		t.Run(name, func(t *testing.T) {
			a := isolated(t)
			now := time.Date(2026, 12, 13, 12, 0, 0, 0, helsinkiLoc).Unix()
			a.nowFn = func() time.Time { return time.Unix(now, 0) }
			post(t, a, fmt.Sprintf(`{"data":{"gw_mac":"GW","tags":{
				"A":{"id":"A","temperature":-12,"humidity":80,"pressure":101300,"timestamp":%[1]d},
				"B":{"id":"B","temperature":-11,"humidity":80,"pressure":101300,"timestamp":%[1]d},
				"C":{"id":"C","temperature":5,"humidity":40,"pressure":101300,"timestamp":%[1]d}}}}`, now-60), 200)
			_, err := a.Exec("UPDATE sensors SET name=CASE mac WHEN 'A' THEN 'Piha' WHEN 'B' THEN 'Yard' ELSE 'Fridge' END")
			check(t, err)
			expect := func(want string) {
				t.Helper()
				_, err := a.refreshPicks(t.Context())
				check(t, err)
				outdoor, _, err := a.roleMACs(t.Context(), "GW")
				check(t, err)
				if got := strings.Join(outdoor, ","); got != want {
					t.Fatalf("got %q, want %q", got, want)
				}
			}
			expect("A")
			_, err = a.Exec(change)
			check(t, err)
			expect("B")
			expect("B")
		})
	}
}

// A flat battery leaves the saved pick in place, so only silence reveals it.
func TestSilentOutdoorSensorIsReplaced(t *testing.T) {
	a := isolated(t)
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, helsinkiLoc).Unix()
	a.nowFn = func() time.Time { return time.Unix(now, 0) }
	send := func(macs string) {
		t.Helper()
		var tags []string
		for _, mac := range strings.Fields(macs) {
			tags = append(tags, fmt.Sprintf(`"%[1]s":{"id":"%[1]s","temperature":-12,"humidity":80,"pressure":101300,"timestamp":%[2]d}`, mac, now-60))
		}
		post(t, a, `{"data":{"gw_mac":"GW","tags":{`+strings.Join(tags, ",")+`}}}`, 200)
	}
	expect := func(want string) {
		t.Helper()
		_, err := a.refreshPicks(t.Context())
		check(t, err)
		outdoor, _, err := a.roleMACs(t.Context(), "GW")
		check(t, err)
		if got := strings.Join(outdoor, ","); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	send("A B")
	_, err := a.Exec("UPDATE sensors SET name=CASE mac WHEN 'A' THEN 'Piha' ELSE 'Yard' END")
	check(t, err)
	expect("A")
	now += 2 * 86400
	send("B")
	expect("A")
	now += 2 * 86400
	send("B")
	expect("B")
	send("A B")
	expect("B")
}

func TestMigrationTurnsRolesIntoChoices(t *testing.T) {
	longDesc, longPlace := strings.Repeat("ä", 500), strings.Repeat("y", 64)
	for name, tc := range map[string]struct{ sensors, outdoor, indoor, model string }{
		"both":         {`('OUT','x','outdoor','','',0),('B','x','indoor','','',0),('A','x','indoor','','',1)`, "OUT", `["B","A"]`, "OUT|B"},
		"indoor only":  {`('B','x','indoor','','',0)`, "", `["B"]`, "|B"},
		"outdoor only": {`('OUT','x','outdoor','','',0)`, "OUT", "auto", "OUT|"},
		"none":         {`('B','x','','','',0)`, "auto", "auto", ""},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "old.db")
			conn, err := sql.Open("sqlite", path)
			check(t, err)
			entries, err := migrations.ReadDir("migrations")
			check(t, err)
			for _, e := range entries[:13] {
				script, err := migrations.ReadFile("migrations/" + e.Name())
				check(t, err)
				_, err = conn.Exec(string(script))
				check(t, err)
			}
			_, err = conn.Exec(`PRAGMA user_version=13;
				INSERT INTO sensors(mac,name,role,location_type,description,hidden) VALUES`+tc.sensors+`,
				('N1','Tag','','living_room','By the sofa.',0),
				('N2','Bedroom 2','','bedroom','',0),
				('N3','Tag','','freezer','',0),
				('N4','Tag','','other','',0),
				('N5','Tag','','bedroom',?,0),
				('N6','Tag','',?,?,0);
				INSERT INTO energy_models(created,kind,base_kw,ua_kw_per_k) VALUES(1,'fit',1,1),(2,'seed',1,1);`, longDesc, longPlace, longDesc)
			check(t, err)
			check(t, conn.Close())
			a := boot(t, path, "secret")
			cfg, err := a.EnergyConfig(t.Context(), "")
			check(t, err)
			text := func(v sql.NullString) string {
				if !v.Valid {
					return "auto"
				}
				return v.String
			}
			if text(cfg.OutdoorSensor) != tc.outdoor || text(cfg.IndoorSensors) != tc.indoor {
				t.Fatalf("got %q and %q", text(cfg.OutdoorSensor), text(cfg.IndoorSensors))
			}
			models, err := a.EnergyModels(t.Context(), "")
			check(t, err)
			for _, m := range models {
				if m.Kind == "fit" && m.Sensors != tc.model || m.Kind == "seed" && m.Sensors != "" {
					t.Fatalf("%s model has sensors %q", m.Kind, m.Sensors)
				}
			}
			for mac, want := range map[string]string{
				"N1": "Location: living room. By the sofa.",
				"N2": "",
				"N3": "Location: freezer.",
				"N4": "",
				"N5": "Location: bedroom. " + longDesc,
				"N6": "Location: " + longPlace + ". " + longDesc,
			} {
				s, err := a.GetSensor(t.Context(), mac)
				check(t, err)
				if s.Description != want {
					t.Errorf("%s: got note %q, want %q", mac, s.Description, want)
				}
			}
			// The longest note must survive a save from the settings page.
			c, csrf := signIn(t, a)
			var admin struct{ Settings settings }
			check(t, json.Unmarshal(call(t, a, "GET", "/api/admin", "", 200, c, "").Body.Bytes(), &admin))
			raw, err := json.Marshal(admin.Settings)
			check(t, err)
			call(t, a, "POST", "/api/admin/settings", string(raw), 200, c, csrf)
			s, err := a.GetSensor(t.Context(), "N6")
			check(t, err)
			if s.Description != "Location: "+longPlace+". "+longDesc {
				t.Errorf("the note changed on save: %q", s.Description)
			}
		})
	}
}

func TestSensorSetKeyAndSensorsChanged(t *testing.T) {
	if got := (sensorSet{outdoor: "OUT", indoor: []string{"B", "A"}}).key(); got != "OUT|A B" {
		t.Fatalf("got %q, want %q", got, "OUT|A B")
	}
	if got := (sensorSet{indoor: []string{"IN"}}).key(); got != "|IN" {
		t.Fatalf("got %q, want %q", got, "|IN")
	}
	if got := (sensorSet{outdoor: "OUT"}).key(); got != "OUT|" {
		t.Fatalf("got %q, want %q", got, "OUT|")
	}

	a := isolated(t)
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, helsinkiLoc).Unix()
	a.nowFn = func() time.Time { return time.Unix(now, 0) }
	post(t, a, fmt.Sprintf(`{"data":{"gw_mac":"GW","tags":{
		"OUT":{"id":"OUT","temperature":-10,"humidity":80,"pressure":101300,"timestamp":%[1]d},
		"IN1":{"id":"IN1","temperature":21,"humidity":40,"pressure":101300,"timestamp":%[1]d},
		"IN2":{"id":"IN2","temperature":20,"humidity":40,"pressure":101300,"timestamp":%[1]d}}}}`, now-60), 200)
	_, err := a.Exec(`UPDATE sensors SET name=CASE mac WHEN 'OUT' THEN 'Outside' WHEN 'IN1' THEN 'Bedroom' ELSE 'Living room' END`)
	check(t, err)
	_, err = a.refreshPicks(t.Context())
	check(t, err)

	c, csrf := signIn(t, a)
	sensorsChanged := func() bool {
		t.Helper()
		var res adminEnergyResponse
		check(t, json.Unmarshal(call(t, a, "GET", "/api/admin/energy", "", 200, c, "").Body.Bytes(), &res))
		return res.SensorsChanged
	}
	// Seed model never flags sensorsChanged.
	if sensorsChanged() {
		t.Fatal("seed model should not flag sensorsChanged")
	}

	// Insert an active fitted model matching the current automatic sensors.
	_, err = a.Exec(`UPDATE energy_models SET active=FALSE WHERE gateway='GW';
		INSERT INTO energy_models(gateway,created,kind,base_kw,ua_kw_per_k,days,active,sensors)
		VALUES('GW',1,'fit',0.4,0.12,30,TRUE,'OUT|IN1 IN2')`)
	check(t, err)
	if sensorsChanged() {
		t.Fatal("matching fitted model should not flag sensorsChanged")
	}

	// Switching manual indoor sensors flags sensorsChanged.
	energyBody := func(choice string) string {
		return `{"enabled":true,"public_visible":false,"area":"FI","price_source":"elering","forecast_source":"","vat_percent":25.5,"margin_c":0,"transfer_day_c":0,"tax_c":0,"comfort_floor":10,"frost_floor":5` + choice + `}`
	}
	call(t, a, "POST", "/api/admin/energy", energyBody(`,"indoor_sensors":["IN1"]`), 200, c, csrf)
	if !sensorsChanged() {
		t.Fatal("changing indoor sensors should flag sensorsChanged")
	}
	// Restoring automatic sensors clears sensorsChanged again.
	call(t, a, "POST", "/api/admin/energy", energyBody(`,"indoor_sensors":null`), 200, c, csrf)
	if sensorsChanged() {
		t.Fatal("restoring original sensors should clear sensorsChanged")
	}
	// Hiding one of the fitted sensors flags sensorsChanged.
	var adm struct{ Settings settings }
	check(t, json.Unmarshal(call(t, a, "GET", "/api/admin", "", 200, c, "").Body.Bytes(), &adm))
	for i := range adm.Settings.Sensors {
		if adm.Settings.Sensors[i].Mac == "IN2" {
			adm.Settings.Sensors[i].Hidden = true
		}
	}
	raw, _ := json.Marshal(adm.Settings)
	call(t, a, "POST", "/api/admin/settings", string(raw), 200, c, csrf)
	if !sensorsChanged() {
		t.Fatal("hiding a fitted sensor should flag sensorsChanged")
	}
}

func TestForgetSensorUpdatesPicksImmediately(t *testing.T) {
	a := isolated(t)
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, helsinkiLoc).Unix()
	a.nowFn = func() time.Time { return time.Unix(now, 0) }
	post(t, a, fmt.Sprintf(`{"data":{"gw_mac":"GW","tags":{
		"A":{"id":"A","temperature":-12,"humidity":80,"pressure":101300,"timestamp":%[1]d},
		"B":{"id":"B","temperature":-11,"humidity":80,"pressure":101300,"timestamp":%[1]d},
		"C":{"id":"C","temperature":21,"humidity":40,"pressure":101300,"timestamp":%[1]d},
		"D":{"id":"D","temperature":20,"humidity":40,"pressure":101300,"timestamp":%[1]d}}}}`, now-60), 200)
	c, csrf := signIn(t, a)
	var adm struct{ Settings settings }
	check(t, json.Unmarshal(call(t, a, "GET", "/api/admin", "", 200, c, "").Body.Bytes(), &adm))
	names := map[string]string{"A": "Piha", "B": "Yard", "C": "Bedroom", "D": "Living room"}
	for i := range adm.Settings.Sensors {
		adm.Settings.Sensors[i].Name = names[adm.Settings.Sensors[i].Mac]
	}
	raw, _ := json.Marshal(adm.Settings)
	call(t, a, "POST", "/api/admin/settings", string(raw), 200, c, csrf)

	out, _, err := a.roleMACs(t.Context(), "GW")
	check(t, err)
	if strings.Join(out, ",") != "A" {
		t.Fatalf("got outdoor %v, want [A]", out)
	}

	// Forgetting the picked outdoor sensor via HTTP immediately promotes the spare.
	_, err = a.Exec("DELETE FROM readings WHERE mac='A'")
	check(t, err)
	call(t, a, "POST", "/api/admin/forget", `{"mac":"A"}`, 200, c, csrf)
	out, _, err = a.roleMACs(t.Context(), "GW")
	check(t, err)
	if strings.Join(out, ",") != "B" {
		t.Fatalf("spare outdoor sensor did not take over on forget: got %v, want [B]", out)
	}

	// Forgetting one of two manually chosen indoor sensors keeps the remaining one,
	// and forgetting the last returns indoor selection to automatic.
	energyBody := `{"enabled":true,"public_visible":false,"area":"FI","price_source":"elering","forecast_source":"","vat_percent":25.5,"margin_c":0,"transfer_day_c":0,"tax_c":0,"comfort_floor":10,"frost_floor":5,"indoor_sensors":["C","D"]}`
	call(t, a, "POST", "/api/admin/energy", energyBody, 200, c, csrf)
	_, err = a.Exec("DELETE FROM readings WHERE mac='C'")
	check(t, err)
	call(t, a, "POST", "/api/admin/forget", `{"mac":"C"}`, 200, c, csrf)
	cfg, err := a.EnergyConfig(t.Context(), "GW")
	check(t, err)
	if !cfg.IndoorSensors.Valid || cfg.IndoorSensors.String != `["D"]` {
		t.Fatalf("expected remaining manual indoor sensor [D], got %+v", cfg.IndoorSensors)
	}
}

func TestChosenSensorsAndManualChoices(t *testing.T) {
	a := isolated(t)
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, helsinkiLoc).Unix()
	a.nowFn = func() time.Time { return time.Unix(now, 0) }
	post(t, a, fmt.Sprintf(`{"data":{"gw_mac":"GW","tags":{
		"OUT":{"id":"OUT","temperature":-10,"humidity":80,"pressure":101300,"timestamp":%[1]d},
		"IN":{"id":"IN","temperature":21,"humidity":40,"pressure":101300,"timestamp":%[1]d}}}}`, now-60), 200)
	_, err := a.Exec(`UPDATE sensors SET name=CASE mac WHEN 'OUT' THEN 'Outside' ELSE 'Bedroom' END`)
	check(t, err)
	changed, err := a.refreshPicks(t.Context())
	check(t, err)
	if !changed {
		t.Fatal("initial refreshPicks should report changed")
	}
	// Settled sensors that still fit take the fast path with no changes.
	changed, err = a.refreshPicks(t.Context())
	check(t, err)
	if changed {
		t.Fatal("settled refreshPicks should report unchanged")
	}

	c, csrf := signIn(t, a)
	energy := func(choice string) {
		t.Helper()
		call(t, a, "POST", "/api/admin/energy", `{"enabled":true,"public_visible":false,"area":"FI","price_source":"elering","forecast_source":"","vat_percent":25.5,"margin_c":0,"transfer_day_c":0,"tax_c":0,"comfort_floor":10,"frost_floor":5`+choice+`}`, 200, c, csrf)
	}
	want := func(outdoor, indoor string) {
		t.Helper()
		out, in, err := a.roleMACs(t.Context(), "GW")
		check(t, err)
		if strings.Join(out, ",") != outdoor || strings.Join(in, ",") != indoor {
			t.Fatalf("got %v and %v, want %q and %q", out, in, outdoor, indoor)
		}
	}

	// Explicit blank outdoor ("") uses no outdoor sensor (FMI stand-in), and empty indoor ([]) uses none.
	energy(`,"outdoor_sensor":"","indoor_sensors":[]`)
	want("", "")

	// Manual indoor picking the auto-picked outdoor sensor never double-counts it as outdoor.
	energy(`,"outdoor_sensor":null,"indoor_sensors":["OUT"]`)
	want("", "OUT")

	// Manual outdoor picking the auto-picked indoor sensor never double-counts it as indoor.
	energy(`,"outdoor_sensor":"IN","indoor_sensors":null`)
	want("IN", "")
}
