package main

// Access log of --serve in the Apache / NCSA Combined Log Format, one line per request:
//   1.2.3.4 - - [04/Dec/2026:19:20:01 +0000] "GET / HTTP/1.1" 200 61341 "-" "Mozilla/5.0 ..."

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// accessLog wraps a handler and writes one Combined Log Format line per request. /healthz (the kubelet probes) is
// not logged. With trustProxy the client is the last address of X-Forwarded-For (the one the proxy in front added;
// earlier ones come from the client and can be forged), else the address of the connection.
func accessLog(next http.Handler, out io.Writer, trustProxy bool, now func() time.Time) http.Handler {
	var mu sync.Mutex
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		start := now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		line := fmt.Sprintf("%s - - [%s] \"%s %s %s\" %d %s \"%s\" \"%s\"\n",
			clientAddr(r, trustProxy), start.Format("02/Jan/2006:15:04:05 -0700"),
			logField(r.Method), logField(r.RequestURI), logField(r.Proto), rec.status, sizeField(rec.bytes),
			orDash(logField(r.Referer())), orDash(logField(r.UserAgent())))
		mu.Lock()
		defer mu.Unlock()
		_, _ = io.WriteString(out, line)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status      int
	bytes       int64
	wroteHeader bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if !s.wroteHeader {
		s.status, s.wroteHeader = code, true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	s.wroteHeader = true
	n, err := s.ResponseWriter.Write(b)
	s.bytes += int64(n)
	return n, err
}

func clientAddr(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
			parts := strings.Split(xff[len(xff)-1], ",")
			if ip := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); ip != nil {
				return ip.String()
			}
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return orDash(logField(r.RemoteAddr))
}

// logField escapes what could break the line or fake another one: quotes, backslashes, control characters
// (as Apache does: \" \\ \xhh).
func logField(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(&b, "\\x%02x", c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func sizeField(n int64) string {
	if n == 0 {
		return "-"
	}
	return strconv.FormatInt(n, 10)
}
