// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

type analysisSites struct {
	*app
	t           *testing.T
	cookie      *http.Cookie
	csrf        string
	now         int64
	home, cabin int64
	requests    int
	whileAsking func()
}

func newAnalysisSites(t *testing.T) *analysisSites {
	t.Helper()
	s := &analysisSites{app: isolated(t), t: t, now: time.Now().Unix()}
	s.apiKey = "test"
	allow(t, s.app, "HOME", "CABIN")
	for _, at := range []int64{s.now - 7200, s.now - 3600, s.now - 60} {
		s.send("HOME", at, "S1", "S2")
		s.send("CABIN", at, "C1")
	}
	s.home, s.cabin = s.gatewayID("HOME"), s.gatewayID("CABIN")
	s.cookie, s.csrf = signIn(t, s.app)
	s.client.Transport = stub(func(*http.Request) (*http.Response, error) {
		s.requests++
		if s.whileAsking != nil {
			s.whileAsking()
		}
		return analysisResponse(t, "completed", `{"analysis":"Steady","findings":[],"quality":"Good."}`), nil
	})
	return s
}

func (s *analysisSites) send(gateway string, at int64, macs ...string) {
	s.t.Helper()
	var tags []string
	for _, mac := range macs {
		tags = append(tags, fmt.Sprintf(`%q:{"id":%q,"temperature":20,"humidity":50,"pressure":101325,"timestamp":%d}`, mac, mac, at))
	}
	post(s.t, s.app, fmt.Sprintf(`{"data":{"gw_mac":%q,"tags":{%s}}}`, gateway, strings.Join(tags, ",")), 200)
}

func (s *analysisSites) gatewayID(mac string) int64 {
	s.t.Helper()
	gw, err := s.GatewayByMac(s.t.Context(), mac)
	check(s.t, err)
	return gw.ID
}

func (s *analysisSites) request(method, path, body string, status int, out any) {
	s.t.Helper()
	res := call(s.t, s.app, method, path, body, status, s.cookie, s.csrf)
	if out != nil {
		check(s.t, json.Unmarshal(res.Body.Bytes(), out))
	}
}

func (s *analysisSites) analyze(gateway int64, requestID, extra string, status int) insight {
	s.t.Helper()
	var rep insight
	s.request("POST", "/analyze", fmt.Sprintf(`{"window":"day","gateway":%d,"requestId":%q%s}`, gateway, requestID, extra), status, &rep)
	return rep
}

func (s *analysisSites) save(rep insight, status int) string {
	s.t.Helper()
	body, err := json.Marshal(map[string]any{"report": rep, "snapshot": map[string]any{}})
	check(s.t, err)
	var saved struct{ ID string }
	s.request("POST", "/api/analysis/reports", string(body), status, &saved)
	return saved.ID
}

func (s *analysisSites) setGateways(macs ...string) {
	s.t.Helper()
	var admin struct{ Settings settings }
	s.request("GET", "/api/admin", "", 200, &admin)
	admin.Settings.Gateways = macs
	s.request("POST", "/api/admin/settings", settingsUpdate(s.t, s.app, admin.Settings), 200, nil)
}

func (s *analysisSites) moveSensor() {
	s.t.Helper()
	_, err := s.Exec("UPDATE sensors SET gateway_seen = gateway_seen - 700 WHERE mac='S1'")
	check(s.t, err)
	s.send("CABIN", s.now-5, "S1")
	sn, err := s.GetSensor(s.t.Context(), "S1")
	check(s.t, err)
	if sn.Gateway != "CABIN" {
		s.t.Fatalf("S1 did not move: %q", sn.Gateway)
	}
}

func (s *analysisSites) readdGateway() {
	s.t.Helper()
	s.setGateways("CABIN")
	s.setGateways("CABIN", "HOME")
	s.send("HOME", s.now-7200, "S1", "S2")
	if s.gatewayID("HOME") == s.home {
		s.t.Fatal("re-added gateway kept its old ID")
	}
}

func (s *analysisSites) readdSensor() {
	s.t.Helper()
	_, err := s.Exec("DELETE FROM readings WHERE mac='S1'")
	check(s.t, err)
	s.request("POST", "/api/admin/forget", `{"mac":"S1"}`, 200, nil)
	s.send("HOME", s.now-9000, "S1")
}

func (s *analysisSites) expectReports(want int) {
	s.t.Helper()
	var got int
	check(s.t, s.QueryRow("SELECT count(*) FROM analysis_reports").Scan(&got))
	if got != want {
		s.t.Fatalf("got %d stored reports, want %d", got, want)
	}
}

func (s *analysisSites) expectRequests(want int) {
	s.t.Helper()
	if s.requests != want {
		s.t.Fatalf("got %d OpenAI requests, want %d", s.requests, want)
	}
}

var sourceChanges = map[string]func(*analysisSites){
	"sensor moved":     (*analysisSites).moveSensor,
	"gateway re-added": (*analysisSites).readdGateway,
	"sensor re-added":  (*analysisSites).readdSensor,
}

func TestAnalysisRequestIDIsScopedToGatewayAndRequest(t *testing.T) {
	s := newAnalysisSites(t)
	first := s.analyze(s.home, "shared", "", 200)
	if !first.Saved || first.Scope.GatewayID != s.home {
		t.Fatalf("unexpected report: %+v", first)
	}
	if again := s.analyze(s.home, "shared", "", 200); again.ID != first.ID {
		t.Fatalf("retry returned %q, want %q", again.ID, first.ID)
	}

	s.analyze(s.cabin, "shared", "", 409)
	for _, extra := range []string{
		`,"window":"hour"`, `,"sensors":["S1"]`, `,"metrics":["humidity"]`, `,"objective":"heating"`,
		`,"question":"Why?"`, `,"compareMode":"none"`, `,"timezone":"Europe/Helsinki"`,
	} {
		s.analyze(s.home, "shared", extra, 409)
	}
	s.expectRequests(1)
	s.expectReports(1)

	s.moveSensor()
	if again := s.analyze(s.home, "shared", "", 200); again.ID != first.ID {
		t.Fatalf("retry after a move returned %q, want %q", again.ID, first.ID)
	}
	s.analyze(s.cabin, "shared", "", 409)
	s.expectRequests(1)

	if other := s.analyze(s.cabin, "cabin", "", 200); other.Scope.GatewayID != s.cabin {
		t.Fatalf("report attributed to gateway %d, want %d", other.Scope.GatewayID, s.cabin)
	}
}

func TestAnalysisRejectsReuseOfHiddenReport(t *testing.T) {
	s := newAnalysisSites(t)
	s.analyze(s.home, "hidden", "", 200)
	_, err := s.Exec("UPDATE sensors SET hidden=TRUE WHERE mac='S1'")
	check(t, err)
	s.analyze(s.home, "hidden", "", 409)
	s.expectRequests(1)
}

func TestAnalysisDiscardsReportWhenSourceChangesWhileAsking(t *testing.T) {
	for name, change := range sourceChanges {
		for _, save := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, save %t", name, save), func(t *testing.T) {
				s := newAnalysisSites(t)
				s.whileAsking = func() { change(s) }
				s.analyze(s.home, "stale", fmt.Sprintf(`,"save":%t`, save), 409)
				s.expectRequests(1)
				s.expectReports(0)
			})
		}
	}
}

func TestManualSaveRejectsChangedSource(t *testing.T) {
	for name, change := range sourceChanges {
		t.Run(name, func(t *testing.T) {
			s := newAnalysisSites(t)
			rep := s.analyze(s.home, "manual", `,"save":false`, 200)
			change(s)
			s.save(rep, 409)
			s.expectReports(0)
		})
	}
}

func TestManualSaveIsIdempotent(t *testing.T) {
	s := newAnalysisSites(t)
	rep := s.analyze(s.home, "manual", `,"save":false`, 200)
	id := s.save(rep, 200)
	if id == "" || s.save(rep, 200) != id {
		t.Fatal("repeated save did not return the stored report")
	}

	changed := rep
	changed.AsOf++
	s.save(changed, 409)
	changed = rep
	changed.Scope.Question = "Another question"
	s.save(changed, 409)
	changed = rep
	changed.Scope.GatewayID = s.cabin
	s.save(changed, 409)
	changed = rep
	changed.RequestID = "wrong-gateway"
	changed.Scope.GatewayID = s.cabin
	s.save(changed, 409)
	changed = rep
	changed.RequestID = strings.Repeat("x", 65)
	s.save(changed, 400)
	changed = rep
	changed.Sensors = nil
	s.save(changed, 400)

	s.moveSensor()
	if s.save(rep, 200) != id {
		t.Fatal("repeated save after a move did not return the stored report")
	}
	s.expectReports(1)
}

func TestLegacyUnsavedReportCanBeSaved(t *testing.T) {
	s := newAnalysisSites(t)
	rep := s.analyze(s.home, "legacy", `,"save":false`, 200)
	rep.Scope.GatewayID = 0
	for i := range rep.Sensors {
		rep.Sensors[i].Ownership = ""
	}
	id := s.save(rep, 200)
	if id == "" {
		t.Fatal("legacy report was not saved")
	}
	var detail savedReportDetail
	s.request("GET", "/api/analysis/reports/"+id, "", 200, &detail)
	if detail.Scope.GatewayID != s.home {
		t.Fatalf("saved legacy report got gateway %d, want %d", detail.Scope.GatewayID, s.home)
	}
	for _, sensor := range detail.Sensors {
		if sensor.Ownership == "" {
			t.Fatalf("saved legacy report did not record ownership: %+v", sensor)
		}
	}

	mixed := s.analyze(s.home, "mixed-legacy", `,"save":false`, 200)
	cabin := s.analyze(s.cabin, "cabin-sensor", `,"save":false`, 200)
	mixed.Scope.GatewayID = 0
	mixed.Sensors = append(mixed.Sensors, cabin.Sensors...)
	for i := range mixed.Sensors {
		mixed.Sensors[i].Ownership = ""
	}
	s.save(mixed, 409)
}

func TestMovedSensorReportStaysAtOriginalGateway(t *testing.T) {
	s := newAnalysisSites(t)
	rep := s.analyze(s.home, "moved", "", 200)
	s.moveSensor()
	_, err := s.Exec("UPDATE sensors SET gateway_seen=gateway_seen-700 WHERE mac='S2'")
	check(t, err)
	s.send("CABIN", s.now-5, "S2")

	var admin, public struct {
		Gateways           []overviewGateway
		ConfiguredGateways []overviewGateway
	}
	s.request("GET", "/api/overview", "", 200, &admin)
	check(t, json.Unmarshal(call(t, s.app, "GET", "/api/overview", "", 200, nil, "").Body.Bytes(), &public))
	if len(public.Gateways) != 1 || public.Gateways[0].ID != s.cabin || public.ConfiguredGateways != nil {
		t.Fatalf("empty site appeared in public overview: %+v", public)
	}
	if len(admin.Gateways) != 1 || len(admin.ConfiguredGateways) != 2 || admin.ConfiguredGateways[0].ID != s.home {
		t.Fatalf("empty site missing from signed-in History: %+v", admin)
	}

	s.request("GET", "/api/analysis/reports/"+rep.ID, "", 200, nil)
	for gateway, want := range map[int64]int64{s.home: 1, s.cabin: 0} {
		var list struct{ Total int64 }
		s.request("GET", fmt.Sprintf("/api/analysis/reports?gateway=%d", gateway), "", 200, &list)
		if list.Total != want {
			t.Fatalf("gateway %d lists %d reports, want %d", gateway, list.Total, want)
		}
	}

	start, end := rep.Scope.Start, rep.Scope.End
	chart := func(start, end int64, extra string, status int) []string {
		t.Helper()
		var viz vizResponse
		s.request("POST", "/api/analyze/visualization",
			fmt.Sprintf(`{"type":"timeseries","metric":"temperature","start":%d,"end":%d%s}`, start, end, extra), status, &viz)
		var macs []string
		for _, sn := range viz.Sensors {
			macs = append(macs, sn.Mac)
		}
		return macs
	}
	inReport := fmt.Sprintf(`,"reportId":%q`, rep.ID)
	for _, extra := range []string{"", `,"sensors":["S1","S2"]`, fmt.Sprintf(`,"gateway":%d`, s.home)} {
		if macs := chart(start, end, inReport+extra, 200); strings.Join(macs, ",") != "S1,S2" {
			t.Fatalf("chart with %q shows %v", extra, macs)
		}
	}
	baseline := rep.Scope.Baseline[0]
	chart(start, end, inReport+fmt.Sprintf(`,"compareMode":"custom","compareStart":%d,"compareEnd":%d`, baseline.Start, baseline.End), 200)

	chart(start, end, inReport+`,"sensors":["C1"]`, 400)
	chart(start, end, inReport+fmt.Sprintf(`,"gateway":%d`, s.cabin), 404)
	chart(start, end+1, inReport, 400)
	chart(rep.Scope.earliestStart()-1, end, inReport, 400)
	chart(start, end, inReport+fmt.Sprintf(`,"compareMode":"custom","compareStart":%d,"compareEnd":%d`, start, end+1), 400)
	chart(start, end, fmt.Sprintf(`,"gateway":%d,"sensors":["S1"]`, s.home), 400)

	_, err = s.Exec("UPDATE sensors SET hidden=TRUE WHERE mac='S1'")
	check(t, err)
	chart(start, end, inReport, 404)
	s.request("GET", "/api/analysis/reports/"+rep.ID, "", 404, nil)
}

func TestSavedReportChartsNeverReadOutsideTheReport(t *testing.T) {
	s := newAnalysisSites(t)
	rep := s.analyze(s.home, "bounded", "", 200)
	s.moveSensor()
	start, end, earliest := rep.Scope.Start, rep.Scope.End, rep.Scope.earliestStart()
	if start-7*86400 >= earliest {
		t.Fatalf("report from %d already covers the previous week", earliest)
	}
	// The first reading is just before the report, where its value would carry into the first hour.
	for _, at := range []int64{earliest - 60, start - 7*86400 + 3600, start - 10*86400 + 3600} {
		_, err := s.Exec("INSERT INTO readings(mac,measured,received,temperature,humidity,pressure) VALUES('S1',?,?,87.65,50,101)", at, s.now)
		check(t, err)
	}

	chart := func(kind, extra string, status int) string {
		t.Helper()
		body := fmt.Sprintf(`{"type":%q,"metric":"temperature","sensors":["S1"],"start":%d,"end":%d%s}`, kind, start, end, extra)
		return call(t, s.app, "POST", "/api/analyze/visualization", body, status, s.cookie, s.csrf).Body.String()
	}
	saved := fmt.Sprintf(`,"reportId":%q`, rep.ID)
	live := fmt.Sprintf(`,"gateway":%d`, s.cabin)
	if !strings.Contains(chart("baseline_band", live, 200), "87.65") {
		t.Fatal("the site's own chart should include the outside readings")
	}
	for _, kind := range []string{"baseline_band", "period_comparison"} {
		if body := chart(kind, saved, 200); strings.Contains(body, "87.65") {
			t.Fatalf("%s read outside the report: %s", kind, body)
		}
		chart(kind, saved+`,"compareMode":"previous_week"`, 400)
		chart(kind, live+`,"compareMode":"previous_week"`, 200)
	}
	if body := chart("baseline_band", saved+`,"compareMode":"preset"`, 200); strings.Contains(body, "87.65") {
		t.Fatalf("preset band read outside the report: %s", body)
	}

	// A baseline left at its default is dropped when the report does not cover it.
	first := fmt.Sprintf(`{"type":"period_comparison","metric":"temperature","sensors":["S1"],"start":%d,"end":%d%s`, earliest, earliest+3600, saved)
	s.request("POST", "/api/analyze/visualization", first+"}", 200, nil)
	s.request("POST", "/api/analyze/visualization", first+`,"compareMode":"previous"}`, 400, nil)
}

func TestCompareRequiresOneGateway(t *testing.T) {
	s := newAnalysisSites(t)
	a := s.analyze(s.home, "home", "", 200)
	b := s.analyze(s.cabin, "cabin", "", 200)
	reject := func() {
		t.Helper()
		s.request("GET", "/api/analysis/compare?a="+a.ID+"&b="+b.ID, "", 400, nil)
		s.request("POST", "/api/analysis/compare/analyze", fmt.Sprintf(`{"a":%q,"b":%q}`, a.ID, b.ID), 400, nil)
	}
	reject()
	_, err := s.Exec("UPDATE analysis_reports SET gateway=''; UPDATE sensors SET gateway=''; DELETE FROM gateways")
	check(t, err)
	reject()
	for path, want := range map[string]int{"/api/analysis/reports": 0, "/api/analysis/reports?legacy=true": 2} {
		var list struct{ Total int }
		s.request("GET", path, "", 200, &list)
		if list.Total != want {
			t.Fatalf("%s returned %d reports, want %d", path, list.Total, want)
		}
	}
	s.expectRequests(2)
}

func TestCompareRechecksReportsAfterAsking(t *testing.T) {
	s := newAnalysisSites(t)
	a := s.analyze(s.home, "first", "", 200)
	b := s.analyze(s.home, "second", "", 200)
	body := fmt.Sprintf(`{"a":%q,"b":%q}`, a.ID, b.ID)
	s.request("POST", "/api/analysis/compare/analyze", body, 200, nil)
	s.whileAsking = func() { s.setGateways("CABIN") }
	s.request("POST", "/api/analysis/compare/analyze", body, 409, nil)
	s.expectRequests(4)
	s.expectReports(0)
}
