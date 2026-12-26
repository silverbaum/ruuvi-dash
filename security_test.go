// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestPasswordTransport(t *testing.T) {
	a := isolated(t)
	a.proxy = netip.MustParseAddr("10.0.0.1")
	a.localBridge = netip.MustParseAddr("172.30.225.1")
	for _, tt := range []struct {
		url, addr, proto string
		secure, https    bool
	}{
		{"http://localhost", "127.0.0.1:1234", "", true, false},
		{"http://[::1]:8000", "[::1]:1234", "", true, false},
		{"http://localhost", "172.30.225.1:2345", "", true, false},
		{"http://localhost", "192.0.2.1:1234", "", false, false},
		{"http://dashboard.test", "127.0.0.1:1234", "", false, false},
		{"http://dashboard.test", "192.0.2.1:1234", "https", false, false},
		{"http://dashboard.test", "10.0.0.1:1234", "http", false, false},
		{"http://dashboard.test", "10.0.0.1:1234", "https,http", false, false},
		{"http://dashboard.test", "10.0.0.1:1234", "https", true, true},
		{"https://dashboard.test", "192.0.2.1:1234", "", true, true},
	} {
		for _, path := range []string{"/api/login", "/analyze", "/api/analyze/preview"} {
			r := httptest.NewRequest("POST", tt.url+path, strings.NewReader("{}"))
			r.RemoteAddr = tt.addr
			r.Header.Set("X-Ruuvi-Login", "1")
			if tt.proto != "" {
				r.Header.Set("X-Forwarded-Proto", tt.proto)
			}
			w := httptest.NewRecorder()
			a.routes().ServeHTTP(w, r)
			want := 403
			if tt.secure {
				want = 401
			}
			if w.Code != want || (w.Header().Get("Strict-Transport-Security") != "") != tt.https || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Frame-Options") != "DENY" || w.Header().Get("Permissions-Policy") == "" {
				t.Fatalf("%+v %s: %d %v", tt, path, w.Code, w.Header())
			}
		}
	}
	c, _ := signIn(t, a)
	r := httptest.NewRequest("GET", "http://dashboard.test/api/admin", nil)
	r.AddCookie(c)
	w := httptest.NewRecorder()
	a.routes().ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("remote plaintext session accepted")
	}
	r = httptest.NewRequest("POST", "https://dashboard.test/api/login", strings.NewReader("{}"))
	w = httptest.NewRecorder()
	a.routes().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("login header not required")
	}
}

func TestRejectCrossOriginWrites(t *testing.T) {
	a := isolated(t)
	for _, path := range []string{"/api/login", "/analyze", "/api/analyze/preview", "/api/admin/settings"} {
		r := httptest.NewRequest("POST", "http://localhost"+path, strings.NewReader(sample(100, 10)))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("X-Ruuvi-Login", "1")
		r.Header.Set("Origin", "https://other.test")
		w := httptest.NewRecorder()
		a.routes().ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("%s returned %d", path, w.Code)
		}
	}
}

func TestSessionRevocationAndRenewal(t *testing.T) {
	a := isolated(t)
	now := time.Now()
	a.nowFn = func() time.Time { return now }
	c, csrf := signIn(t, a)
	other, _ := signIn(t, a)
	now = now.Add(89 * 24 * time.Hour)
	updated := call(t, a, "GET", "/api/admin", "", 200, c, "").Result().Cookies()[0]
	if updated.MaxAge != 90*86400 || updated.Value == c.Value {
		t.Fatal("missing renewal")
	}
	call(t, a, "POST", "/api/logout", "{}", 200, updated, csrf)
	for _, cookie := range []*http.Cookie{c, updated} {
		call(t, a, "GET", "/api/admin", "", 401, cookie, "")
		call(t, a, "POST", "/api/admin/settings", "{}", 401, cookie, csrf)
		r := httptest.NewRequest("GET", "https://localhost/api/admin", nil)
		r.AddCookie(cookie)
		if a.renew(httptest.NewRecorder(), r) == nil {
			t.Fatal("revoked session renewed")
		}
	}
	renewed := call(t, a, "GET", "/api/admin", "", 200, other, "").Result().Cookies()[0]
	now = now.Add(2 * 24 * time.Hour)
	call(t, a, "GET", "/api/admin", "", 401, other, "")
	call(t, a, "GET", "/api/admin", "", 200, renewed, "")
	check(t, a.Close())
	b := boot(t, a.path, a.password)
	call(t, b, "GET", "/api/admin", "", 401, updated, "")
}

func TestSharedPasswordThrottle(t *testing.T) {
	a := isolated(t)
	now := time.Now()
	a.nowFn = func() time.Time { return now }
	cookie, csrf := signIn(t, a)
	for _, path := range []string{"/api/login", "/analyze", "/api/analyze/preview", "/api/login", "/analyze"} {
		call(t, a, "POST", path, `{"password":"wrong"}`, 401, nil, "")
	}
	for _, path := range []string{"/api/login", "/analyze", "/api/analyze/preview"} {
		w := call(t, a, "POST", path, `{"password":"wrong"}`, 429, nil, "")
		if w.Header().Get("Retry-After") != "1" {
			t.Fatal("missing retry duration")
		}
	}
	call(t, a, "POST", "/analyze", "{}", 503, cookie, csrf)
	now = now.Add(time.Second)
	call(t, a, "POST", "/analyze", "password=wrong", 401, nil, "")
	if call(t, a, "POST", "/api/login", `{"password":"wrong"}`, 429, nil, "").Header().Get("Retry-After") != "2" {
		t.Fatal("cooldown did not grow")
	}
	now = now.Add(2 * time.Second)
	signIn(t, a)
	call(t, a, "POST", "/api/login", `{"password":"wrong"}`, 401, nil, "")
	signIn(t, a)
}

func TestGatewayIndependentOfSourceAndProxy(t *testing.T) {
	a := isolated(t)
	a.proxy = netip.MustParseAddr("10.0.0.1")
	for _, tt := range []struct {
		addr, proto, origin string
	}{
		{"203.0.113.25:1234", "", ""},
		{"198.51.100.15:4321", "", ""},
		{"10.0.0.1:1234", "http", "https://other.test"},
		{"10.0.0.1:1234", "https", ""},
	} {
		r := httptest.NewRequest("POST", "http://192.0.2.50:5000/request", strings.NewReader(sample(100, 10)))
		r.RemoteAddr = tt.addr
		if tt.proto != "" {
			r.Header.Set("X-Forwarded-Proto", tt.proto)
		}
		if tt.origin != "" {
			r.Header.Set("Origin", tt.origin)
		}
		w := httptest.NewRecorder()
		a.routes().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("gateway from %s returned %d", tt.addr, w.Code)
		}
	}
	count(t, a, 1)
}

func TestUpstreamRedirects(t *testing.T) {
	a := isolated(t)
	for _, tt := range []struct {
		client         *http.Client
		method, target string
		want           int
	}{
		{a.client, "POST", "https://api.openai.com/other", 1},
		{a.client, "POST", "https://elsewhere.test", 1},
		{a.energyClient, "GET", "https://elsewhere.test", 1},
		{a.energyClient, "GET", "http://feed.test/other", 1},
		{a.energyClient, "GET", "https://feed.test/other", 2},
	} {
		calls := 0
		tt.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			if calls > 1 {
				return makeHTTPResponse(200, ""), nil
			}
			resp := makeHTTPResponse(307, "")
			resp.Header.Set("Location", tt.target)
			return resp, nil
		})
		url := "https://feed.test/data"
		if tt.method == "POST" {
			url = a.endpoint
		}
		req, err := http.NewRequest(tt.method, url, strings.NewReader("test"))
		check(t, err)
		resp, err := tt.client.Do(req)
		check(t, err)
		resp.Body.Close()
		if calls != tt.want {
			t.Errorf("%s to %s made %d requests", tt.method, tt.target, calls)
		}
	}
}

func TestLoginErrorMessages(t *testing.T) {
	a := isolated(t)
	now := time.Now()
	a.nowFn = func() time.Time { return now }
	login := func(body string, code int, want string) {
		t.Helper()
		w := call(t, a, "POST", "/api/login", body, code, nil, "")
		var got struct{ Message string }
		check(t, json.Unmarshal(w.Body.Bytes(), &got))
		if got.Message != want {
			t.Fatalf("message %q, want %q", got.Message, want)
		}
	}
	const wrong = "Incorrect password. Check it and try again."
	for range 5 {
		login(`{"password":"wrong"}`, 401, wrong)
	}
	// The wait in the message must match the limiter, also for the correct password.
	login(`{"password":"wrong"}`, 429, "Too many sign-in attempts. Wait 1 second, then try again.")
	now = now.Add(time.Second)
	login(`{"password":"wrong"}`, 401, wrong)
	login(`{"password":"`+a.password+`"}`, 429, "Too many sign-in attempts. Wait 2 seconds, then try again.")
	a.password = ""
	login(`{"password":"wrong"}`, 404, "Sign-in is turned off. Set RUUVIDASH_PASSWORD on the server, then restart it.")
}
