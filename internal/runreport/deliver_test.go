package runreport

import (
	"context"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDeliverPosts(t *testing.T) {
	var method, path, ctype, auth, ua string
	var hasAuth bool
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path, ctype, ua = r.Method, r.URL.RequestURI(), r.Header.Get("Content-Type"), r.Header.Get("User-Agent")
		auth = r.Header.Get("Authorization")
		_, hasAuth = r.Header["Authorization"]
		body, _ = io.ReadAll(r.Body)
	}))
	defer srv.Close()
	payload := []byte("{\"a\": 1}\n\x00 tail")
	if err := Deliver(context.Background(), Target{URL: srv.URL + "/a/b?x=1", Timeout: time.Second}, payload); err != nil {
		t.Fatal(err)
	}
	if method != "POST" || path != "/a/b?x=1" || ctype != "application/json" || string(body) != string(payload) {
		t.Errorf("got %s %s %s %q", method, path, ctype, body)
	}
	if hasAuth {
		t.Errorf("Authorization sent without a token file: %q", auth)
	}
	if !strings.HasPrefix(ua, "onebuilder/") {
		t.Errorf("User-Agent = %q", ua)
	}
	tok := writeFile(t, "token", "secret\n")
	if err := Deliver(context.Background(), Target{URL: srv.URL, TokenFile: tok, Timeout: time.Second}, payload); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer secret" {
		t.Errorf("Authorization = %q", auth)
	}
}

func TestDeliverStatus(t *testing.T) {
	var code atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(int(code.Load())) }))
	defer srv.Close()
	t0 := Target{URL: srv.URL, Timeout: time.Second}
	code.Store(204)
	if err := Deliver(context.Background(), t0, nil); err != nil {
		t.Fatal(err)
	}
	code.Store(500)
	err := Deliver(context.Background(), t0, nil)
	if err == nil || err.Error() != "the receiver answered 500 Internal Server Error" {
		t.Fatalf("err = %v", err)
	}
}

func TestDeliverRedirectIsNotDelivered(t *testing.T) {
	var hit atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit.Store(true) }))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer srv.Close()
	err := Deliver(context.Background(), Target{URL: srv.URL, Timeout: time.Second}, []byte("x"))
	if err == nil || !strings.Contains(err.Error(), "the receiver answered 302") {
		t.Fatalf("err = %v", err)
	}
	if hit.Load() {
		t.Error("the redirect was followed")
	}
}

func TestDeliverTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	err := Deliver(context.Background(), Target{URL: srv.URL, Timeout: 100 * time.Millisecond}, nil)
	if err == nil || err.Error() != "no answer within 100ms" {
		t.Fatalf("err = %v", err)
	}
}

func TestDeliverCA(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	ca := writeFile(t, "ca.pem", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})))
	if err := Deliver(context.Background(), Target{URL: srv.URL, CAFile: ca, Timeout: time.Second}, nil); err != nil {
		t.Fatal(err)
	}
	if err := Deliver(context.Background(), Target{URL: srv.URL, Timeout: time.Second}, nil); err == nil {
		t.Error("an unknown certificate was trusted")
	}
}

func TestDeliverFileErrors(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "none")
	cases := []struct {
		name string
		t    Target
		want string
	}{
		{"missing token", Target{URL: "http://127.0.0.1:1", TokenFile: missing}, "cannot read report.token_file"},
		{"empty token", Target{URL: "http://127.0.0.1:1", TokenFile: writeFile(t, "t", " \n")}, "report.token_file is empty"},
		{"two lines", Target{URL: "http://127.0.0.1:1", TokenFile: writeFile(t, "t2", "\n s3cr3t\nm0re \n")}, "the token file holds more than one line"},
		{"carriage return", Target{URL: "http://127.0.0.1:1", TokenFile: writeFile(t, "t3", "s3cr3t\rm0re")}, "the token file holds more than one line"},
		{"missing ca", Target{URL: "http://127.0.0.1:1", CAFile: missing}, "cannot read report.ca_file"},
		{"bad ca", Target{URL: "http://127.0.0.1:1", CAFile: writeFile(t, "c", "not pem")}, "report.ca_file holds no PEM certificate"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.t.Timeout = time.Second
			err := Deliver(context.Background(), c.t, nil)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
			if strings.Contains(err.Error(), "s3cr3t") || strings.Contains(err.Error(), "m0re") {
				t.Fatalf("the error holds the token: %v", err)
			}
		})
	}
}

func TestDeliverErrorHidesURLAndToken(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	tok := writeFile(t, "token", "t0ken")
	err = Deliver(context.Background(), Target{URL: "http://" + addr + "/p?token=s3cr3t", TokenFile: tok, Timeout: time.Second}, nil)
	if err == nil || !strings.HasPrefix(err.Error(), "cannot reach the receiver: ") {
		t.Fatalf("err = %v", err)
	}
	for _, bad := range []string{"s3cr3t", "t0ken", "/p"} {
		if strings.Contains(err.Error(), bad) {
			t.Errorf("the error contains %q: %v", bad, err)
		}
	}
}
