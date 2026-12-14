package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func signIn(t *testing.T, a *app) (*http.Cookie, string) {
	t.Helper()
	data, err := json.Marshal(map[string]string{"password": a.password})
	check(t, err)
	w := call(t, a, "POST", "/api/login", string(data), 200, nil, "")
	c := w.Result().Cookies()[0]
	if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.MaxAge != 90*86400 || c.Path != "/" || c.Name != "__Host-ruuvidash-admin" {
		t.Fatal(c)
	}
	response := call(t, a, "GET", "/api/overview", "", 200, c, "")
	var result struct{ CSRF string }
	check(t, json.Unmarshal(response.Body.Bytes(), &result))
	if result.CSRF == "" {
		t.Fatal("no session token")
	}
	return c, result.CSRF
}

func TestLockedAndCSRF(t *testing.T) {
	a := isolated(t)
	call(t, a, "POST", "/api/login", `{"password":"secret ☀"}`, 401, nil, "")
	for _, path := range []string{"/api/admin", "/api/admin/backup"} {
		call(t, a, "GET", path, "", 401, nil, "")
	}
	c, csrf := signIn(t, a)
	_, other := signIn(t, a)
	for _, path := range []string{"/api/admin/settings", "/api/admin/prune", "/api/admin/forget", "/api/logout"} {
		call(t, a, "GET", path, "", 405, c, csrf)
		call(t, a, "POST", path, "{}", 401, nil, csrf)
		call(t, a, "POST", path, "{}", 403, c, "")
		call(t, a, "POST", path, "{}", 403, c, other)
	}
	out := call(t, a, "POST", "/api/logout", "{}", 200, c, csrf)
	if out.Result().Cookies()[0].MaxAge >= 0 {
		t.Fatal("cookie not cleared")
	}
	a = boot(t, filepath.Join(t.TempDir(), "locked.db"), "   ")
	call(t, a, "POST", "/api/login", "{}", 404, nil, "")
	call(t, a, "GET", "/api/admin", "", 404, nil, "")
	call(t, a, "POST", "/analyze", "password=", 401, nil, "")
}

func TestPersistentSettingsSessionAndBackup(t *testing.T) {
	a := isolated(t)
	data, err := os.ReadFile("testdata/gateway.json")
	check(t, err)
	post(t, a, string(data), 200)
	c, csrf := signIn(t, a)
	res := call(t, a, "GET", "/api/admin", "", 200, c, "")
	if strings.Contains(res.Body.String(), "secret") {
		t.Fatal("leaked secret")
	}
	var body struct{ Settings settings }
	check(t, json.Unmarshal(res.Body.Bytes(), &body))
	cfg := body.Settings
	cfg.Sensors[0].Hidden = true
	cfg.Sensors[1].Name = "Kitchen"
	cfg.Sensors[1].Pinned = true
	cfg.ArchiveDays = 30
	cfg.InactiveHours = 72
	cfg.Sensors[0], cfg.Sensors[1] = cfg.Sensors[1], cfg.Sensors[0]
	cfg.RecordIntervalSeconds = 60
	cfg.Retention = 55
	cfg.Stale = 123
	cfg.Gateways = []string{"second", "new"}
	cfg.Site = "Test site"
	cfg.Model = "model-x"
	cfg.Effort = "medium"
	raw, err := json.Marshal(cfg)
	check(t, err)
	call(t, a, "POST", "/api/admin/settings", string(raw), 200, c, csrf)
	snapshot := call(t, a, "GET", "/api/admin/backup", "", 200, c, "")
	path := filepath.Join(t.TempDir(), "backup.db")
	check(t, os.WriteFile(path, snapshot.Body.Bytes(), 0600))
	check(t, a.Close())
	for _, dbPath := range []string{a.path, path} {
		b := boot(t, dbPath, a.password)
		call(t, b, "GET", "/api/admin", "", 200, c, "")
		config, err := b.Settings(t.Context())
		check(t, err)
		gateways, err := b.Gateways(t.Context())
		check(t, err)
		if len(gateways) != 2 || gateways[0].Mac != "NEW" || gateways[1].Mac != "SECOND" ||
			config.RecordIntervalSeconds != 60 || config.Retention != 55 || config.Stale != 123 || config.ArchiveDays != 30 || config.InactiveHours != 72 || config.Site != "Test site" || config.Model != "model-x" || config.Effort != "medium" {
			t.Fatal("missing saved settings", gateways, config)
		}
		post(t, b, string(data), 403)
		post(t, b, strings.Replace(sample(1700000002, 20), "GW", "new", 1), 200)
		post(t, b, strings.Replace(sample(1700000003, 21), "GW", "SECOND", 1), 200)
		sensors, err := b.list(t.Context(), false)
		check(t, err)
		if len(sensors) != 2 || !sensors[0].Pinned || sensors[0].Name != "Kitchen" || sensors[0].Position != 0 {
			t.Fatal(sensors)
		}
		count(t, b, 4)
		preview := call(t, b, "POST", "/api/admin/prune", `{"before":1700000001}`, 200, c, csrf)
		if !strings.Contains(preview.Body.String(), `"count":1`) {
			t.Fatal(preview.Body)
		}
		count(t, b, 4)
		call(t, b, "POST", "/api/admin/prune", `{"before":1700000001,"confirm":true}`, 200, c, csrf)
		count(t, b, 3)
		check(t, b.Close())
	}
	rotated := boot(t, a.path, "different")
	call(t, rotated, "GET", "/api/admin", "", 401, c, "")
}

func TestAdminWriteRollsBack(t *testing.T) {
	a := isolated(t)
	post(t, a, sample(time.Now().Unix(), 20), 200)
	c, csrf := signIn(t, a)
	var data struct{ Settings settings }
	res := call(t, a, "GET", "/api/admin", "", 200, c, "")
	check(t, json.Unmarshal(res.Body.Bytes(), &data))
	cfg := data.Settings
	cfg.RecordOnChange = true
	cfg.Gateways = []string{"wrong"}
	cfg.Sensors[0].Name = "wrong"
	unknown := cfg.Sensors[0]
	unknown.Mac = "unknown"
	cfg.Sensors = append(cfg.Sensors, unknown)
	raw, err := json.Marshal(cfg)
	check(t, err)
	call(t, a, "POST", "/api/admin/settings", string(raw), 400, c, csrf)
	policy, err := a.Recording(t.Context())
	check(t, err)
	gateways, err := a.Gateways(t.Context())
	check(t, err)
	list, err := a.Sensors(t.Context())
	check(t, err)
	if policy.RecordOnChange || len(gateways) != 1 || gateways[0].Mac != "GW" || list[0].Name != "" {
		t.Fatal("partial settings update")
	}
}

func TestAdminGatewaysPreserveStatusAndValidation(t *testing.T) {
	a := isolated(t)
	if sendPacket(a, sample(100, 20), "Bearer tok").Code != 200 {
		t.Fatal("initial packet failed")
	}
	before, err := a.Gateways(t.Context())
	check(t, err)
	if len(before) != 1 || before[0].LastPost == 0 || !before[0].LastAuthorization.Valid || !before[0].LastAuthorization.Bool {
		t.Fatal(before)
	}
	c, csrf := signIn(t, a)
	var data struct {
		Settings settings
		Gateways []gatewayStatus
	}
	res := call(t, a, "GET", "/api/admin", "", 200, c, "")
	check(t, json.Unmarshal(res.Body.Bytes(), &data))
	cfg := data.Settings
	cfg.Gateways = []string{"gw", "gw2"}
	raw, err := json.Marshal(cfg)
	check(t, err)
	call(t, a, "POST", "/api/admin/settings", string(raw), 200, c, csrf)
	res = call(t, a, "GET", "/api/admin", "", 200, c, "")
	check(t, json.Unmarshal(res.Body.Bytes(), &data))
	if len(data.Gateways) != 2 ||
		data.Gateways[0].Mac != "GW" || data.Gateways[0].LastPost != before[0].LastPost || data.Gateways[0].LastAuthorization == nil || !*data.Gateways[0].LastAuthorization ||
		data.Gateways[1].Mac != "GW2" || data.Gateways[1].LastPost != 0 || data.Gateways[1].LastAuthorization != nil {
		t.Fatal(data.Gateways)
	}
	tooMany := make([]string, maxGateways+1)
	for i := range tooMany {
		tooMany[i] = strings.Repeat("A", 2) + string(rune('0'+i/10)) + string(rune('0'+i%10))
	}
	for _, bad := range [][]string{{" "}, {"a", "A"}, {strings.Repeat("a", 129)}, tooMany} {
		cfg.Gateways = bad
		raw, err = json.Marshal(cfg)
		check(t, err)
		call(t, a, "POST", "/api/admin/settings", string(raw), 400, c, csrf)
	}
	// Clearing all gateways re-enables automatic pairing.
	cfg.Gateways = []string{}
	raw, err = json.Marshal(cfg)
	check(t, err)
	call(t, a, "POST", "/api/admin/settings", string(raw), 200, c, csrf)
	post(t, a, strings.Replace(sample(101, 21), "GW", "fresh", 1), 200)
	after, err := a.Gateways(t.Context())
	check(t, err)
	if len(after) != 1 || after[0].Mac != "FRESH" {
		t.Fatal(after)
	}
}

func TestSensorActivitySurvivesPruning(t *testing.T) {
	a := isolated(t)
	c, csrf := signIn(t, a)
	for _, at := range []int64{200, 300, 100, 300} {
		post(t, a, sample(at, 20), 200)
	}
	const body = `{"mac":"AA"}`
	call(t, a, "POST", "/api/admin/forget", body, 409, c, csrf)
	activity := func(want int64) {
		t.Helper()
		var data struct {
			Settings settings
			Activity []struct {
				Mac                  string
				First, Last, Samples int64
			}
		}
		res := call(t, a, "GET", "/api/admin", "", 200, c, "")
		check(t, json.Unmarshal(res.Body.Bytes(), &data))
		if len(data.Settings.Sensors) != 1 || len(data.Activity) != 1 {
			t.Fatal(res.Body)
		}
		row := data.Activity[0]
		if row.Mac != "AA" || row.First != 100 || row.Last != 300 || row.Samples != want {
			t.Fatal(row)
		}
	}
	activity(3)
	_, err := a.Prune(t.Context(), 200)
	check(t, err)
	activity(2)
	_, err = a.Prune(t.Context(), 301)
	check(t, err)
	activity(0)
	call(t, a, "POST", "/api/admin/forget", body, 200, c, csrf)
	rows, err := a.Activity(t.Context())
	check(t, err)
	sensors, err := a.Sensors(t.Context())
	check(t, err)
	if len(rows)+len(sensors) != 0 {
		t.Fatal(rows, sensors)
	}
}

func TestLifecycleOrder(t *testing.T) {
	a := isolated(t)
	c, csrf := signIn(t, a)
	var data struct{ Settings settings }
	res := call(t, a, "GET", "/api/admin", "", 200, c, "")
	check(t, json.Unmarshal(res.Body.Bytes(), &data))
	cfg := data.Settings
	if cfg.Stale != 600 || cfg.InactiveHours != 24 || cfg.ArchiveDays != 7 {
		t.Fatal(cfg)
	}
	for _, bad := range [][3]int64{{3600, 1, 7}, {600, 48, 2}, {600, 0, 1}, {600, 24, 3651}} {
		cfg.Stale, cfg.InactiveHours, cfg.ArchiveDays = bad[0], bad[1], bad[2]
		raw, err := json.Marshal(cfg)
		check(t, err)
		call(t, a, "POST", "/api/admin/settings", string(raw), 400, c, csrf)
	}
}

func TestRecordingIntervalChangesOnSave(t *testing.T) {
	a := isolated(t)
	post(t, a, sample(100, 10), 200)
	c, csrf := signIn(t, a)
	var data struct{ Settings settings }
	res := call(t, a, "GET", "/api/admin", "", 200, c, "")
	check(t, json.Unmarshal(res.Body.Bytes(), &data))
	save := func(seconds int64, status int) {
		t.Helper()
		data.Settings.RecordIntervalSeconds = seconds
		raw, err := json.Marshal(data.Settings)
		check(t, err)
		call(t, a, "POST", "/api/admin/settings", string(raw), status, c, csrf)
	}
	save(60, 200)
	save(-1, 400)
	save(4294967296, 400)
	res = call(t, a, "GET", "/api/admin", "", 200, c, "")
	check(t, json.Unmarshal(res.Body.Bytes(), &data))
	if data.Settings.RecordIntervalSeconds != 60 {
		t.Fatal(data.Settings)
	}
	post(t, a, sample(120, 12), 200)
	post(t, a, sample(140, 14), 200)
	count(t, a, 2)
	post(t, a, sample(160, 16), 200)
	count(t, a, 2)
	post(t, a, sample(161, 17), 200)
	save(0, 200)
	post(t, a, sample(162, 18), 200)
	post(t, a, sample(163, 19), 200)
	savedTimes(t, a, "AA", 100, 160, 161, 162, 163)
	count(t, a, 5)
}
