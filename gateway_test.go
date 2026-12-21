// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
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

func TestExternalHTTPGatewayContract(t *testing.T) {
	body, err := os.ReadFile("testdata/gateway.json")
	check(t, err)
	want, err := os.ReadFile("testdata/gateway-response.json")
	check(t, err)
	for _, auth := range []string{"", "Bearer gateway-test"} {
		a := isolated(t)
		a.gatewayAuthorization = auth
		for _, method := range []string{"POST", "GET", "PUT"} {
			r := httptest.NewRequest(method, "http://192.0.2.50:5000/request", strings.NewReader(string(body)))
			r.RemoteAddr = "203.0.113.25:1234"
			r.Header.Set("Content-Type", "application/json")
			if auth != "" {
				r.Header.Set("Authorization", auth)
			}
			w := httptest.NewRecorder()
			a.routes().ServeHTTP(w, r)
			if method != "POST" {
				if w.Code != 405 {
					t.Fatalf("%s status %d", method, w.Code)
				}
				continue
			}
			if w.Code != 200 || w.Header().Get("Location") != "" {
				t.Fatalf("HTTP upload status %d", w.Code)
			}
			assertSameJSON(t, w.Body.Bytes(), want)
		}
	}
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
			gateways, err := a.Gateways(t.Context())
			check(t, err)
			if len(gateways) != 0 {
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
			if strings.Contains(admin, key) || !strings.Contains(admin, `"mac":"GW"`) || !strings.Contains(admin, `"lastAuthorization":true`) || !strings.Contains(admin, `"gatewayAuthRequired":true`) {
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
		gateways, err := a.Gateways(t.Context())
		check(t, err)
		if len(gateways) != 1 || gateways[0].Mac != "GW" || !gateways[0].LastAuthorization.Valid || gateways[0].LastAuthorization.Bool != (len(headers) > 0) {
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
			gateways, err := a.Gateways(t.Context())
			if err != nil || (w.Code != 200 && w.Code != 403) || len(gateways) != 1 || (w.Code == 200) != (gateways[0].Mac == mac) {
				t.Errorf("gateway %s status %d, error %v", mac, w.Code, err)
			}
		})
	}
	wg.Wait()
	count(t, a, 1)
}

func TestMultiGatewayAndNormalization(t *testing.T) {
	for _, bad := range []string{"AA,,BB", "AA,aa", strings.Repeat("a", 129)} {
		t.Setenv("RUUVIDASH_GATEWAY", bad)
		if s, err := openStore(filepath.Join(t.TempDir(), "bad.db")); err == nil {
			s.Close()
			t.Fatalf("accepted invalid RUUVIDASH_GATEWAY %q", bad)
		}
	}
	t.Setenv("RUUVIDASH_GATEWAY", "aa:bb, cc:dd")
	t.Setenv("RUUVIDASH_GATEWAY_AUTHORIZATION", "")
	s, err := openStore(filepath.Join(t.TempDir(), "multi.db"))
	check(t, err)
	defer s.Close()
	a, err := newApp(s, "")
	check(t, err)
	if sendPacket(a, strings.Replace(sample(100, 10), "GW", "aa:bb", 1), "Bearer tok").Code != 200 {
		t.Fatal("lowercase first gateway rejected")
	}
	if sendPacket(a, strings.Replace(sample(101, 11), "GW", "CC:DD", 1)).Code != 200 {
		t.Fatal("second gateway rejected")
	}
	if sendPacket(a, strings.Replace(sample(102, 12), "GW", "EE:FF", 1)).Code != 403 {
		t.Fatal("unlisted gateway accepted")
	}
	gateways, err := a.Gateways(t.Context())
	check(t, err)
	if len(gateways) != 2 ||
		gateways[0].Mac != "AA:BB" || gateways[0].LastPost == 0 || !gateways[0].LastAuthorization.Valid || !gateways[0].LastAuthorization.Bool ||
		gateways[1].Mac != "CC:DD" || gateways[1].LastPost == 0 || !gateways[1].LastAuthorization.Valid || gateways[1].LastAuthorization.Bool {
		t.Fatal(gateways)
	}
	count(t, a, 2)

	// Auto-pairing normalizes incoming lowercase MACs.
	auto := isolated(t)
	post(t, auto, strings.Replace(sample(200, 15), "GW", "gw:01", 1), 200)
	post(t, auto, strings.Replace(sample(201, 16), "GW", "GW:01", 1), 200)
	post(t, auto, strings.Replace(sample(202, 17), "GW", "gw:02", 1), 403)
	paired, err := auto.Gateways(t.Context())
	check(t, err)
	if len(paired) != 1 || paired[0].Mac != "GW:01" {
		t.Fatal(paired)
	}
}
