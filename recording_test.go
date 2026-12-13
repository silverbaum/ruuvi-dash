// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func changeRecorder(t *testing.T) *app {
	t.Helper()
	a := isolated(t)
	cfg, err := a.Settings(t.Context())
	check(t, err)
	settings := editableConfig(cfg)
	settings.RecordOnChange = true
	check(t, a.Configure(t.Context(), settings))
	return a
}

func savedTimes(t *testing.T, a *app, mac string, want ...int64) {
	t.Helper()
	rows, err := a.Query("SELECT measured FROM readings WHERE mac=? AND NOT provisional ORDER BY measured", mac)
	check(t, err)
	defer rows.Close()
	var times []int64
	for rows.Next() {
		var at int64
		check(t, rows.Scan(&at))
		times = append(times, at)
	}
	check(t, rows.Err())
	if !slices.Equal(times, want) {
		t.Fatalf("%s saved at %v, want %v", mac, times, want)
	}
}

func TestChangeRecordingDriftSpikeAndRestart(t *testing.T) {
	a := changeRecorder(t)
	post(t, a, sample(100, 20), 200)
	post(t, a, sample(110, 20.05), 200)
	post(t, a, sample(120, 20.099), 200)
	post(t, a, sample(120, 30), 200)
	count(t, a, 2)
	savedTimes(t, a, "AA", 100)
	check(t, a.Close())

	a = boot(t, a.path, "")
	r, err := a.Latest(t.Context(), "AA")
	check(t, err)
	if !r.Provisional || r.Temperature != 20.099 {
		t.Fatal(r)
	}
	post(t, a, sample(130, 20.1), 200)
	post(t, a, sample(131, 30), 200)
	post(t, a, sample(132, 20.1), 200)
	post(t, a, sample(431, 20.1), 200)
	savedTimes(t, a, "AA", 100, 130, 131, 132)
	post(t, a, sample(432, 20.1), 200)
	savedTimes(t, a, "AA", 100, 130, 131, 132, 432)
	count(t, a, 5)
}

func TestChangeRecordingThresholds(t *testing.T) {
	t.Setenv("RUUVIDASH_ACCEL_UNIT", "mg")
	a := changeRecorder(t)
	for _, test := range []struct {
		name, below, reached string
	}{
		{"temperature", "-0.099", "-0.1"},
		{"humidity", "50.499", "49.5"},
		{"pressure", "101276", "101275"},
		{"accelX", "199", "-200"},
		{"accelY", "-199", "200"},
		{"accelZ", "1199", "800"},
	} {
		t.Run(test.name, func(t *testing.T) {
			values := map[string]string{"temperature": "0", "humidity": "50", "pressure": "101325", "accelX": "0", "accelY": "0", "accelZ": "1000"}
			for i, value := range []string{values[test.name], test.below, test.reached} {
				values[test.name] = value
				raw, err := json.Marshal(values)
				check(t, err)
				body := fmt.Sprintf(`{"data":{"gw_mac":"GW","tags":{"%s":{"id":"tag","timestamp":%d,%s}}}`, test.name, 100+i, raw[1:])
				post(t, a, body, 200)
			}
			savedTimes(t, a, test.name, 100, 102)
		})
	}
}

func TestChangeRecordingVectorAndMissingAxes(t *testing.T) {
	t.Setenv("RUUVIDASH_ACCEL_UNIT", "g")
	a := changeRecorder(t)
	for i, axes := range []string{
		`"accelX":0,"accelY":0,"accelZ":1`,
		`"accelX":0.1,"accelY":0.1,"accelZ":1`,
		`"accelX":0.12,"accelY":0.16,"accelZ":1`,
		`"accelX":1,"accelY":0,"accelZ":0`,
		`"accelX":0,"accelY":1,"accelZ":0`,
		`"accelX":0,"accelY":1,"accelZ":null`,
		`"accelX":0,"accelY":1`,
		`"accelX":0,"accelY":1,"accelZ":0`,
	} {
		body := strings.Replace(sample(100+int64(i), 20), `"timestamp"`, axes+`,"timestamp"`, 1)
		post(t, a, body, 200)
	}
	savedTimes(t, a, "AA", 100, 102, 103, 104, 105, 107)
	count(t, a, 6)
}

func TestChangeRecordingLateArrivalsAndRetention(t *testing.T) {
	a := changeRecorder(t)
	for _, at := range []int64{1000, 1300, 1320, 900, 700, 1100} {
		post(t, a, sample(at, 20), 200)
	}
	post(t, a, sample(1150, 21), 200)
	post(t, a, sample(1150, 99), 200)
	savedTimes(t, a, "AA", 700, 1000, 1150, 1300)
	r, err := a.Latest(t.Context(), "AA")
	check(t, err)
	if r.Measured != 1320 || !r.Provisional {
		t.Fatal(r)
	}
	_, err = a.Prune(t.Context(), 1320)
	check(t, err)
	post(t, a, sample(1330, 20), 200)
	savedTimes(t, a, "AA", 1330)
	count(t, a, 1)
}

func TestSteadyStreamAndIndependentSensors(t *testing.T) {
	a := changeRecorder(t)
	var p packet
	check(t, json.Unmarshal([]byte(strings.Replace(sample(1, 20), `"timestamp":1`, `"timestamp":null`, 1)), &p))
	for now := int64(100); now <= 700; now++ {
		if now == 150 {
			p.Data.Tags["BB"] = p.Data.Tags["AA"]
		}
		result, err := a.ingest(t.Context(), p, now)
		check(t, err)
		if result.inserted != int64(len(p.Data.Tags)) {
			t.Fatal("live update lost", now, result)
		}
	}
	savedTimes(t, a, "AA", 100, 400, 700)
	savedTimes(t, a, "BB", 150, 450)
	count(t, a, 6)
}

func TestChangeRecordingValidation(t *testing.T) {
	a := isolated(t)
	c, csrf := signIn(t, a)
	var data struct{ Settings settings }
	res := call(t, a, "GET", "/api/admin", "", 200, c, "")
	check(t, json.Unmarshal(res.Body.Bytes(), &data))
	for _, edit := range []func(*settings){
		func(s *settings) { s.MaxIntervalSeconds = 0 },
		func(s *settings) { s.MaxIntervalSeconds = 4294967296 },
		func(s *settings) { s.TemperatureChange = 0 },
		func(s *settings) { s.HumidityChange = -1 },
		func(s *settings) { s.PressureChange = 0.0000001 },
		func(s *settings) { s.AccelerationChange = 0 },
	} {
		cfg := data.Settings
		cfg.RecordOnChange = true
		edit(&cfg)
		raw, err := json.Marshal(cfg)
		check(t, err)
		call(t, a, "POST", "/api/admin/settings", string(raw), 400, c, csrf)
	}
	policy, err := a.Recording(t.Context())
	check(t, err)
	if policy.RecordOnChange {
		t.Fatal("invalid setting enabled change recording")
	}
}
