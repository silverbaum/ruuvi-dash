//go:build liveanalysis

// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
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
	res, err := server.Client().PostForm(server.URL+"/analyze?window=hour&timezone=Europe%2FHelsinki", url.Values{"password": {a.password}})
	check(t, err)
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("analysis failed with HTTP %d", res.StatusCode)
	}
	var result insight
	check(t, json.NewDecoder(res.Body).Decode(&result))
	if !result.valid() || len(result.Coverage) == 0 || result.Timezone != zone.String() || result.AsOf < now {
		t.Fatal("invalid live report")
	}
	t.Logf("Live report validated: %d findings for %d sensors", len(result.Findings), len(result.Coverage))
}
