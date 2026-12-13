// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func assertSameJSON(t *testing.T, got, want []byte) {
	t.Helper()
	var a, b any
	check(t, json.Unmarshal(got, &a))
	check(t, json.Unmarshal(want, &b))
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("got %s, expected %s", got, want)
	}
}

func sendPacket(a *app, body string, auth ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/request", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	for _, value := range auth {
		r.Header.Add("Authorization", value)
	}
	w := httptest.NewRecorder()
	a.routes().ServeHTTP(w, r)
	return w
}

func TestGatewayResponse(t *testing.T) {
	a := isolated(t)
	body := `{"data":{"gw_mac":"GW","coordinates":"","timestamp":"123","tags":{"BB":{"id":"different","temperature":-2.5,"humidity":75,"pressure":100500,"accelY":0.012,"rssi":-71,"dataFormat":5,"timestamp":"122"}}}}`
	w := sendPacket(a, body, "legacy-key")
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" {
		t.Fatal(w.Code, w.Header())
	}
	want := `{"data":{"BB":{"id":"different","temperature":-2.5,"humidity":75,"pressure":100.5,"accelX":null,"accelY":null,"accelZ":null}},"status":"success"}`
	assertSameJSON(t, w.Body.Bytes(), []byte(want))
	for _, at := range []string{"122", "121"} {
		late := strings.Replace(strings.Replace(body, "-2.5", "21", 1), `"122"`, at, 1)
		assertSameJSON(t, post(t, a, late, 200).Body.Bytes(), []byte(want))
	}
	check(t, a.Close())
	a = boot(t, a.path, "")
	w = sendPacket(a, sample(200, 20))
	assertSameJSON(t, w.Body.Bytes(), []byte(strings.Replace(want, `"BB":`, `"AA":{"id":"AA","temperature":20,"humidity":50,"pressure":101.325,"accelX":null,"accelY":null,"accelZ":null},"BB":`, 1)))
	_, err := a.Exec("UPDATE sensors SET hidden=TRUE WHERE mac='AA'")
	check(t, err)
	w = post(t, a, `{"data":{"gw_mac":"GW","tags":{}}}`, 200)
	assertSameJSON(t, w.Body.Bytes(), []byte(want))
	count(t, a, 3)
	w = post(t, a, `{"data":{"gw_mac":"unknown","tags":{}}}`, 403)
	assertSameJSON(t, w.Body.Bytes(), []byte(`{"status":"error","message":"Unknown gateway"}`))
	w = post(t, a, "{", 400)
	assertSameJSON(t, w.Body.Bytes(), []byte(`{"status":"error","message":"Invalid JSON payload"}`))
}

func TestGatewayAuthorization(t *testing.T) {
	for _, scheme := range []string{"", "Bearer ", "Token ", "Basic "} {
		t.Run("header "+scheme, func(t *testing.T) {
			a := isolated(t)
			key := scheme + "dGVzdDprZXk="
			t.Setenv("RUUVIDASH_GATEWAY_AUTHORIZATION", key)
			a, err := newApp(a.store, a.password)
			check(t, err)
			for _, headers := range [][]string{nil, {"wrong"}, {key, key}, {strings.ToUpper(key)}, {a.password}} {
				w := sendPacket(a, sample(100, 10), headers...)
				if w.Code != 403 || strings.Contains(w.Body.String(), key) {
					t.Fatal("bad credential response", w.Code)
				}
			}
			cfg, err := a.Settings(t.Context())
			check(t, err)
			if cfg.Gateway != "" || cfg.LastPost != 0 || cfg.LastAuthorization.Valid {
				t.Fatal("unauthorized packet paired gateway")
			}
			count(t, a, 0)
			w := sendPacket(a, sample(100, 10), key)
			if w.Code != 200 || strings.Contains(w.Body.String(), key) {
				t.Fatal("valid authorization failed")
			}
			other := strings.Replace(sample(101, 20), "GW", "other", 1)
			if sendPacket(a, other, key).Code != 403 || sendPacket(a, sample(102, 22)).Code != 403 {
				t.Fatal("both checks must pass")
			}
			count(t, a, 1)
			c, _ := signIn(t, a)
			admin := call(t, a, "GET", "/api/admin", "", 200, c, "").Body.String()
			if strings.Contains(admin, key) || !strings.Contains(admin, `"lastAuthorization":true`) || !strings.Contains(admin, `"gatewayAuthRequired":true`) {
				t.Fatal("incorrect gateway diagnostics")
			}
		})
	}
}

func TestGatewayLegacyHeadersAndPrepairing(t *testing.T) {
	t.Setenv("RUUVIDASH_GATEWAY", "GW")
	t.Setenv("RUUVIDASH_API_KEY", "example-sender-only")
	t.Setenv("RUUVIDASH_GATEWAY_AUTHORIZATION", "")
	s, err := openStore(filepath.Join(t.TempDir(), "paired.db"))
	check(t, err)
	defer s.Close()
	a, err := newApp(s, "")
	check(t, err)
	post(t, a, strings.Replace(sample(100, 10), "GW", "other", 1), 403)
	for i, headers := range [][]string{{"some-key"}, {"Bearer some-key"}, {"Token some-key"}, {"Basic dGVzdDprZXk="}, nil} {
		w := sendPacket(a, sample(100+int64(i), 10), headers...)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		cfg, err := a.Settings(t.Context())
		check(t, err)
		if !cfg.LastAuthorization.Valid || cfg.LastAuthorization.Bool != (len(headers) > 0) {
			t.Fatal("incorrect header presence")
		}
	}
	count(t, a, 5)
}

func TestGatewayConcurrentPairing(t *testing.T) {
	a := isolated(t)
	var wg sync.WaitGroup
	for _, mac := range []string{"A", "B"} {
		wg.Go(func() {
			body := strings.Replace(sample(100, 10), "GW", mac, 1)
			w := sendPacket(a, body)
			cfg, err := a.Settings(t.Context())
			if err != nil || (w.Code != 200 && w.Code != 403) || (w.Code == 200) != (cfg.Gateway == mac) {
				t.Errorf("gateway %s status %d, error %v", mac, w.Code, err)
			}
		})
	}
	wg.Wait()
	count(t, a, 1)
}
