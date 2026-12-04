package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAccessLog(t *testing.T) {
	var buf bytes.Buffer
	at := time.Date(2026, 12, 4, 19, 20, 1, 0, time.UTC)
	h := accessLog(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("hello"))
	}), &buf, true, func() time.Time { return at })

	req := httptest.NewRequest("GET", "/?a=1", nil)
	req.RemoteAddr = "10.42.0.5:51234"
	req.Header.Set("X-Forwarded-For", "6.6.6.6, 1.2.3.4") // first one forged by the client, last one added by the proxy
	req.Header.Set("User-Agent", "curl/8 \"x\"\n10.0.0.1 - - fake line")
	h.ServeHTTP(httptest.NewRecorder(), req)

	want := `1.2.3.4 - - [04/Dec/2026:19:20:01 +0000] "GET /?a=1 HTTP/1.1" 200 5 "-" "curl/8 \"x\"\x0a10.0.0.1 - - fake line"` + "\n"
	if got := buf.String(); got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}

	buf.Reset()
	req = httptest.NewRequest("GET", "/missing", nil)
	req.RemoteAddr = "10.42.0.5:51234"
	req.Header.Set("Referer", "https://example.org/")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if got := buf.String(); !strings.HasPrefix(got, `10.42.0.5 - - [`) || !strings.Contains(got, `" 404 19 "https://example.org/" "-"`) {
		t.Errorf("404 line: %q", got)
	}

	buf.Reset()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/healthz", nil))
	if buf.Len() != 0 {
		t.Errorf("/healthz logged: %q", buf.String())
	}
}

func TestAccessLogNoTrust(t *testing.T) {
	var buf bytes.Buffer
	h := accessLog(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }),
		&buf, false, time.Now)
	req := httptest.NewRequest("HEAD", "/", nil)
	req.RemoteAddr = "10.42.0.5:51234"
	req.Header.Set("X-Forwarded-For", "6.6.6.6")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if got := buf.String(); !strings.HasPrefix(got, "10.42.0.5 ") || !strings.Contains(got, `"HEAD / HTTP/1.1" 204 - `) {
		t.Errorf("got %q", got)
	}
}
