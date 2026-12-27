// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"fmt"
	"math"
	"testing"
)

func TestExploreEventsAndFrames(t *testing.T) {
	a := isolated(t)
	t.Setenv("RUUVIDASH_ACCEL_UNIT", "g")
	send := func(at, temp, h, x, z int) {
		post(t, a, fmt.Sprintf(`{"data":{"gw_mac":"GW","tags":{"A":{"id":"A","timestamp":%d,"temperature":%d,"humidity":%d,"pressure":100000,"accelX":%d,"accelY":0,"accelZ":%d}}}}`, at, temp, h, x, z), 200)
	}
	send(1000, 20, 50, 0, 1)
	send(1030, 17, 65, 1, 0)
	send(1020, 20, 50, 0, 1)
	send(1040, 17, 65, 0, 2)
	send(1050, 17, 65, 0, 1)
	send(1750, 10, 90, 1, 0)
	send(1760, 10, 90, 1, 0)
	w := call(t, a, "GET", "/api/explore?start=1000&end=1800", "", 200, nil, "")
	var result map[string]*timeline
	check(t, json.Unmarshal(w.Body.Bytes(), &result))
	track := result["A"]
	if track == nil || len(track.Events) != 5 {
		t.Fatal(w.Body)
	}
	for i, kind := range []string{"cooling", "humidity", "rotation", "motion", "gap"} {
		if track.Events[i].Kind != kind {
			t.Fatal(track.Events)
		}
	}
	if track.Events[2].Amount != 90 || track.Events[4].Amount != 700 {
		t.Fatal(track.Events)
	}
	agg, err := a.explore(t.Context(), 1000, 86500, 1800)
	check(t, err)
	b := agg["A"]
	if len(b.Samples) != 2 || len(b.Frames) != 5 || b.Frames[0].Time != 1020 || b.Frames[1].Time != 1030 || b.Frames[2].Time != 1040 || b.Frames[3].Time != 1050 {
		t.Fatal(b.Frames, b.Samples)
	}
	if b.Stats["temperature"].Count != 7 || b.Stats["temperature"].Low != 10 || b.Stats["temperature"].SD < 3 || b.Stats["dewPoint"].Count != 7 {
		t.Fatal(b.Stats)
	}
	if s := b.Stats["temperature"]; s.LowTime != 1750 || s.High != 20 || s.HighTime != 1000 {
		t.Fatal(s)
	}
	gap, err := a.explore(t.Context(), 1100, 1740, 1800)
	check(t, err)
	if len(gap["A"].Events) != 1 || gap["A"].Events[0].Kind != "gap" || len(gap["A"].Samples) != 0 {
		t.Fatal(gap)
	}
	_, err = a.Exec("UPDATE sensors SET hidden=1")
	check(t, err)
	hidden, err := a.explore(t.Context(), 1000, 1800, 1800)
	check(t, err)
	if len(hidden) != 0 {
		t.Fatal(hidden)
	}
	call(t, a, "GET", "/api/explore?start=100&end=1", "", 400, nil, "")
}

func TestDewPointAndMissingMeasurements(t *testing.T) {
	a := isolated(t)
	post(t, a, sample(10, 20), 200)
	latest, err := a.list(t.Context(), false)
	check(t, err)
	d := latest[0].Latest.DewPoint
	if d == nil || math.Abs(*d-9.255) > .01 {
		t.Fatal(d)
	}
	_, err = a.Exec("INSERT INTO readings(mac,measured,received,temperature,humidity,pressure) VALUES('AA',11,11,20,0,100)")
	check(t, err)
	h, err := a.history(t.Context(), 0, 10000, "dewPoint")
	check(t, err)
	if len(h["AA"]) != 1 || h["AA"][0].Count != 1 || h["AA"][0].Mean != *d {
		t.Fatal(h)
	}
	data, err := a.explore(t.Context(), 0, 10000, 12)
	check(t, err)
	v := data["AA"]
	if v.Stats["dewPoint"].Count != 1 || len(v.Frames) != 0 || len(v.Events) != 0 || v.Samples[0].Acceleration != nil {
		t.Fatal(v)
	}
}

func TestTimelineBoundsAndSuppression(t *testing.T) {
	a := isolated(t)
	_, err := a.Exec(`INSERT INTO gateways(mac) VALUES ('GW'); INSERT INTO sensors(mac,gateway) VALUES ('AA','GW');
 WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM n WHERE i<1200)
 INSERT INTO readings(mac,measured,received,temperature,humidity,pressure,accel_x,accel_y,accel_z)
 SELECT 'AA',1+300*i,1+300*i,20,45,101,0,0,CASE WHEN i%2=0 THEN 1 ELSE -1 END FROM n`)
	check(t, err)
	result, err := a.explore(t.Context(), 0, 360002, 360002)
	check(t, err)
	track := result["AA"]
	if len(track.Events) != eventLimit || track.Omitted != 1000 || track.Events[0].Time != 300301 || track.Events[eventLimit-1].Time != 360001 {
		t.Fatal("expected most recent changes in time order", track.Omitted)
	}
	if len(track.Samples) > 480 || len(track.Frames) > 480+2*eventLimit || track.Stats["acceleration"].Count != 1201 {
		t.Fatal("unbounded playback or dropped samples")
	}
	d := newExploreDetector(&timeline{})
	if !d.alert("cooling", 1, 100, -2) || d.alert("cooling", 100, 110, -2) || !d.alert("humidity", 100, 110, 15) || !d.alert("cooling", 399, 400, -3) {
		t.Fatal("cooldown must be per event type")
	}
}
