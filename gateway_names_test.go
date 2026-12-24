// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func allow(t *testing.T, a *app, gateways ...string) {
	t.Helper()
	for _, mac := range gateways {
		check(t, a.AddGateway(t.Context(), mac))
	}
}

func TestSensorsFollowTheirGateway(t *testing.T) {
	a := isolated(t)
	allow(t, a, "HOME", "CABIN")
	at := int64(1700000000)
	send := func(gateway string, now int64, macs ...string) {
		t.Helper()
		tags := []string{}
		for _, mac := range macs {
			tags = append(tags, fmt.Sprintf(`"%s":{"id":"%s","temperature":20,"humidity":50,"pressure":101325,"timestamp":%d}`, mac, mac, now))
		}
		var p packet
		check(t, json.Unmarshal([]byte(`{"data":{"gw_mac":"`+gateway+`","tags":{`+strings.Join(tags, ",")+`}}}`), &p))
		_, err := a.ingest(t.Context(), p, now)
		check(t, err)
	}
	expect := func(mac, want string) {
		t.Helper()
		s, err := a.GetSensor(t.Context(), mac)
		check(t, err)
		if s.Gateway != want {
			t.Fatalf("%s belongs to %q, want %q", mac, s.Gateway, want)
		}
	}
	send("home", at, "A", "B")
	send("cabin", at+10, "B", "C")
	expect("A", "HOME")
	expect("B", "HOME")
	expect("C", "CABIN")
	// Both hear B, so it stays put while the first gateway keeps reporting it.
	send("home", at+600, "B")
	send("cabin", at+1200, "B")
	expect("B", "HOME")
	send("cabin", at+1201, "B")
	expect("B", "CABIN")
	// A sensor whose gateway was removed moves at once.
	_, err := a.Exec("DELETE FROM gateways WHERE mac='CABIN'")
	check(t, err)
	send("home", at+1202, "C")
	expect("C", "HOME")
}

func TestGatewayNames(t *testing.T) {
	a := isolated(t)
	allow(t, a, "11:22", "33:44")
	post(t, a, strings.Replace(sample(100, 20), "GW", "11:22", 1), 200)
	post(t, a, strings.ReplaceAll(strings.Replace(sample(100, 20), "GW", "33:44", 1), "AA", "BB"), 200)
	c, csrf := signIn(t, a)
	var admin struct {
		Settings settings
		Activity []struct{ Mac, Gateway string }
	}
	load := func() {
		t.Helper()
		admin.Settings = settings{}
		check(t, json.Unmarshal(call(t, a, "GET", "/api/admin", "", 200, c, "").Body.Bytes(), &admin))
	}
	save := func(status int) {
		t.Helper()
		raw, err := json.Marshal(admin.Settings)
		check(t, err)
		call(t, a, "POST", "/api/admin/settings", string(raw), status, c, csrf)
	}
	load()
	if len(admin.Activity) != 2 || admin.Activity[0].Gateway != "11:22" || admin.Activity[1].Gateway != "33:44" {
		t.Fatal(admin.Activity)
	}
	admin.Settings.GatewayNames = map[string]string{"11:22": " Koti ☀ ", "33:44": "Mökki", "unknown": "x"}
	save(200)
	admin.Settings.GatewayNames = nil
	save(200)
	load()
	if n := admin.Settings.GatewayNames; len(n) != 2 || n["11:22"] != "Koti ☀" || n["33:44"] != "Mökki" {
		t.Fatal(n)
	}
	overview := func() (string, []int) {
		t.Helper()
		w := call(t, a, "GET", "/api/overview", "", 200, nil, "")
		var o struct {
			Gateways []overviewGateway
			Sensors  []sensor
		}
		check(t, json.Unmarshal(w.Body.Bytes(), &o))
		ids := []int{}
		for _, s := range o.Sensors {
			ids = append(ids, s.Gateway)
		}
		if len(o.Gateways) != len(ids) || o.Gateways[0].Name != "Koti ☀" {
			t.Fatal(w.Body)
		}
		return w.Body.String(), ids
	}
	body, ids := overview()
	if len(ids) != 2 || ids[0] != 1 || ids[1] != 2 || strings.Contains(body, "11:22") || strings.Contains(body, "33:44") {
		t.Fatal(body)
	}
	// A gateway with only hidden sensors is not public.
	admin.Settings.Sensors[1].Hidden = true
	save(200)
	if body, _ = overview(); strings.Contains(body, "Mökki") {
		t.Fatal(body)
	}
	admin.Settings.GatewayNames["11:22"] = strings.Repeat("ä", 81)
	save(400)
}

func TestGatewayMigrationAssignsExistingSensors(t *testing.T) {
	for _, gateways := range []int{1, 2} {
		path := filepath.Join(t.TempDir(), "old.db")
		conn, err := sql.Open("sqlite", path)
		check(t, err)
		scripts, err := migrations.ReadDir("migrations")
		check(t, err)
		for _, entry := range scripts[:13] {
			script, err := os.ReadFile("migrations/" + entry.Name())
			check(t, err)
			_, err = conn.Exec(string(script))
			check(t, err)
		}
		_, err = conn.Exec("PRAGMA user_version=13; UPDATE config SET inactive_hours=48, archive_days=9; INSERT INTO sensors(mac) VALUES('A')")
		check(t, err)
		for i := range gateways {
			_, err = conn.Exec("INSERT INTO gateways(mac) VALUES(?)", fmt.Sprint("G", i))
			check(t, err)
		}
		check(t, conn.Close())
		a := boot(t, path, "")
		s, err := a.GetSensor(t.Context(), "A")
		check(t, err)
		c, err := a.Settings(t.Context())
		check(t, err)
		if want := map[int]string{1: "G0", 2: ""}[gateways]; s.Gateway != want || c.InactiveDays != 9 || !c.HideInactive {
			t.Fatal(s.Gateway, c.InactiveDays)
		}
	}
}
