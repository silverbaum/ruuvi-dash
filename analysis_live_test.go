//go:build liveanalysis

// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Run only via the explicit live target. Import measurements into a fresh
// database so production labels, site text, sessions and keys cannot be sent.
func TestLiveAnalysis(t *testing.T) {
	path := os.Getenv("RUUVIDASH_ANALYSIS_BACKUP")
	if path == "" {
		t.Skip("use just analysis-live PATH")
	}
	absolute, err := filepath.Abs(path)
	check(t, err)
	source := url.URL{Scheme: "file", Path: absolute, RawQuery: "mode=ro&immutable=1"}
	key := os.Getenv("OPENAI_API_KEY")
	if strings.TrimSpace(key) == "" {
		t.Fatal("missing OPENAI_API_KEY in .env.local")
	}
	t.Setenv("RUUVIDASH_SITE_DESCRIPTION", "Environmental sensors with anonymous labels. Locations unknown.")
	a := isolated(t)
	ctx := t.Context()
	tx, err := a.BeginTx(ctx, nil)
	check(t, err)
	defer tx.Rollback()
	_, err = tx.Exec("ATTACH DATABASE ? AS backup", source.String())
	check(t, err)
	var end int64
	check(t, tx.QueryRow("SELECT max(measured) FROM backup.readings JOIN backup.sensors USING(mac) WHERE NOT hidden").Scan(&end))
	_, err = tx.Exec(`UPDATE config SET (stale,record_on_change,record_interval_seconds,max_interval_seconds) =
 (SELECT stale,record_on_change,record_interval_seconds,max_interval_seconds FROM backup.config WHERE id=1)`)
	check(t, err)
	_, err = tx.Exec(`CREATE TEMP TABLE aliases AS SELECT mac, 'Sensor '||row_number() OVER (ORDER BY mac) AS alias
 FROM backup.sensors WHERE NOT hidden`)
	check(t, err)
	_, err = tx.Exec("INSERT INTO main.sensors(mac) SELECT alias FROM aliases")
	check(t, err)
	// Anchor the snapshot to the test clock even when the file is older.
	now := time.Now().Unix()
	_, err = tx.Exec(`INSERT INTO main.readings(mac,measured,received,temperature,humidity,pressure)
 SELECT alias, measured+?, ?, temperature, humidity, pressure FROM backup.readings JOIN aliases USING(mac)
 WHERE measured>=? ORDER BY measured,id`, now-end, now, end-57*86400)
	check(t, err)
	check(t, tx.Commit())
	cfg, err := a.Settings(ctx)
	check(t, err)
	zone, err := time.LoadLocation("Europe/Helsinki")
	check(t, err)
	for _, windowName := range []string{"hour", "day", "week", "month"} {
		report, err := a.report(ctx, windows[windowName], now, cfg, zone)
		check(t, err)
		if len(report.coverage) == 0 || len(report.coverage) > 10 || !strings.Contains(report.input, "comparison,[Sensor ") {
			t.Fatal("unexpected report scope")
		}
		t.Logf("%s: %d anonymous sensors, %d bytes", windowName, len(report.coverage), len(report.input))
		if windowName == "hour" && len(report.input) > 60000 {
			t.Fatal("hourly report exceeds the live test budget")
		}
	}
	a.apiKey = key
	server := httptest.NewServer(a.routes())
	defer server.Close()
	for _, scope := range []map[string]any{
		{"window": "day", "objective": "overview"},
		{"start": now - 10*86400, "end": now - 3*86400, "objective": "custom",
			"question": "Was a window left open, and how much electricity did heating use?"},
	} {
		scope["timezone"] = zone.String()
		scope["password"] = a.password
		body, err := json.Marshal(scope)
		check(t, err)
		res, err := server.Client().Post(server.URL+"/analyze", "application/json", bytes.NewReader(body))
		check(t, err)
		var result insight
		err = json.NewDecoder(res.Body).Decode(&result)
		res.Body.Close()
		check(t, err)
		if res.StatusCode != 200 || !result.valid() || len(result.Coverage) == 0 || result.Timezone != zone.String() || result.AsOf < now {
			t.Fatalf("invalid live report (HTTP %d) for %v", res.StatusCode, scope["objective"])
		}
		computed := map[string]bool{}
		for _, ev := range result.Evidence {
			computed[ev.ID] = true
		}
		for _, f := range result.Findings {
			if len(f.EvidenceIDs) == 0 {
				t.Fatalf("finding %q has no evidence", f.Title)
			}
			for _, id := range f.EvidenceIDs {
				if !computed[id] {
					t.Fatalf("finding %q cites unknown evidence %s", f.Title, id)
				}
			}
		}
		t.Logf("%v: %d grounded findings for %d sensors", scope["objective"], len(result.Findings), len(result.Coverage))
		t.Logf("analysis: %s", result.Analysis)
	}
}
