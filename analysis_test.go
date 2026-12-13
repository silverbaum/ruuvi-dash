package main

import (
	"encoding/json"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestNonOverlappingWindows(t *testing.T) {
	for key, w := range windows {
		if w.period(-1) != -1 || w.period(0) != 0 || w.period(w.hours*3600-1) != 0 || w.period(w.lookback*3600) != -1 {
			t.Fatal(key)
		}
		if key != "hour" && (w.period(w.hours*3600) != 1 || w.period(w.lookback*3600-1) != 1) {
			t.Fatal(key)
		}
	}
	for age, want := range map[int64]int{1: -1, 22: -1, 24: 1, 25: -1, 48: 1, 72: 1, 73: -1} {
		if windows["hour"].period(age*3600) != want {
			t.Fatal(age)
		}
	}
}

func TestDewAndChanges(t *testing.T) {
	dew := point{Temperature: 20, Humidity: 50}.values()[3]
	if math.Abs(dew-9.26) > .01 || !math.IsNaN(point{Temperature: 20}.values()[3]) {
		t.Fatal(dew)
	}
	var st stats
	var points []moment
	rng := rand.New(rand.NewPCG(50, 1))
	var at int64
	var rise, drop float64
	for range 500 {
		at += int64(rng.IntN(200))
		p := moment{at, rng.Float64() * 24}
		st.track(p, 300)
		for _, prev := range points {
			if p.t-prev.t <= 1800 {
				rise = max(rise, p.v-prev.v)
				drop = min(drop, p.v-prev.v)
			}
		}
		points = append(points, p)
	}
	if st.rise.amount != rise || st.drop.amount != drop {
		t.Fatal(st.rise, st.drop)
	}
}

func TestComparisonAndStaleCutoff(t *testing.T) {
	a := isolated(t)
	const now = 1710000100
	for age, v := range map[int64]float64{10: 20, 20: 30, 30: 20, 86410: 15, 172810: 17, 259210: 16, 43200: 99} {
		post(t, a, sample(now-age, v), 200)
	}
	report, err := a.report(t.Context(), windows["hour"], now, 5)
	check(t, err)
	for _, want := range []string{"temperature_C,focus,3,23.333,20.000,30.000", "temperature_C,baseline,3,16.000,15.000,17.000", "7.333,8.981", "bucket,[AA],temperature_C,focus", "dew_point_C", "humidity_pct", "pressure_kPa", "-10.000"} {
		if !strings.Contains(report, want) {
			t.Fatalf("missing %s in %s", want, report)
		}
	}
	if strings.Contains(report, "latest,[AA]") || strings.Contains(report, "99.000") {
		t.Fatal(report)
	}
}

type stub func(*http.Request) (*http.Response, error)

func (fn stub) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestAnalysisOnDemand(t *testing.T) {
	a := isolated(t)
	a.apiKey = "test"
	requests := 0
	a.client.Transport = stub(func(req *http.Request) (*http.Response, error) {
		requests++
		var body struct {
			Input string
			Store bool
			Text  struct{ Format struct{ Type string } }
		}
		check(t, json.NewDecoder(req.Body).Decode(&body))
		if body.Store || body.Text.Format.Type != "json_schema" || !strings.Contains(body.Input, "latest,[AA]") || !strings.Contains(body.Input, "bucket,") || strings.Contains(body.Input, "stamp") || req.Header.Get("Authorization") != "Bearer test" {
			t.Fatal(body)
		}
		reply := `{"output":[{"type":"reasoning"},{"content":[{"type":"output_text","text":"{\"analysis\":\"Steady\",\"deviation\":false}"}]}]}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})
	c, csrf := signIn(t, a)
	call(t, a, "POST", "/analyze", "", 400, c, csrf)
	post(t, a, sample(time.Now().Unix(), 20), 200)
	call(t, a, "GET", "/api/overview", "", 200, c, "")
	call(t, a, "POST", "/analyze", "", 401, c, "wrong")
	if requests != 0 {
		t.Fatal("unexpected analysis")
	}
	res := call(t, a, "POST", "/analyze?window=hour", "", 200, c, csrf)
	if !strings.Contains(res.Body.String(), `"analysis":"Steady"`) {
		t.Fatal(res.Body)
	}
	call(t, a, "POST", "/analyze", "password=+secret+%E2%98%80+", 200, nil, "")
	if requests != 2 {
		t.Fatal(requests)
	}
	a.client.Transport = stub(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 500, Body: io.NopCloser(strings.NewReader("private upstream error"))}, nil
	})
	res = call(t, a, "POST", "/analyze", "", 502, c, csrf)
	if strings.Contains(res.Body.String(), "private") {
		t.Fatal(res.Body)
	}
}
