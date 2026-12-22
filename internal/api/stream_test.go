package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func streamClient(t *testing.T, o Options, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	o.URL, o.Token = srv.URL, testToken
	o.Sleep = func(context.Context, time.Duration) error { return nil }
	c, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A stream has no size limit, unlike an answer read whole, and no
// deadline while bytes keep coming.
func TestStreamOutgrowsTheLimits(t *testing.T) {
	c := streamClient(t, Options{MaxBody: 8, Timeout: time.Millisecond, StallTimeout: 2 * time.Second}, func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Accept"); got != "application/json" {
			t.Errorf("Accept = %q", got)
		}
		for range 4 {
			_, _ = io.WriteString(w, strings.Repeat("x", 100))
			w.(http.Flusher).Flush()
			time.Sleep(5 * time.Millisecond)
		}
	})
	var out bytes.Buffer
	if err := c.Stream(t.Context(), "/export", Query{"format": {"csv"}}, "text/plain", &out); err != nil || out.Len() != 400 {
		t.Errorf("Stream = %d bytes, %v", out.Len(), err)
	}
}

func TestStreamStalls(t *testing.T) {
	release := make(chan struct{})
	for name, h := range map[string]http.HandlerFunc{
		"before the headers": func(http.ResponseWriter, *http.Request) { <-release },
		"in the body": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, "half")
			w.(http.Flusher).Flush()
			<-release
		},
	} {
		c := streamClient(t, Options{HeaderTimeout: 50 * time.Millisecond, StallTimeout: 50 * time.Millisecond, MaxRetries: -1}, h)
		err := c.Stream(t.Context(), "/export", nil, "text/plain", io.Discard)
		var e *Error
		if !errors.As(err, &e) || !strings.Contains(e.Message, "in time") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	close(release)
}

// A body cut short is an error and isn't asked for again: its first half
// is written already.
func TestStreamCutShort(t *testing.T) {
	calls := 0
	c := streamClient(t, Options{}, func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, "half")
	})
	var out bytes.Buffer
	err := c.Stream(t.Context(), "/export", nil, "text/plain", &out)
	var e *Error
	if !errors.As(err, &e) || e.Code != "incomplete" || calls != 1 || out.String() != "half" {
		t.Errorf("err = %v after %d calls, wrote %q", err, calls, out.String())
	}
}

// Before its first byte a stream retries as any GET, and an error answer
// is an *Error, never written out.
func TestStreamErrors(t *testing.T) {
	calls := 0
	c := streamClient(t, Options{}, func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = io.WriteString(w, `{"error":{"code":"too_many_findings","message":"Too many.","count":10004,"limit":10000}}`)
	})
	var out bytes.Buffer
	err := c.Stream(t.Context(), "/export", nil, "text/plain", &out)
	var e *Error
	if !errors.As(err, &e) || e.Code != "too_many_findings" || e.Count != 10004 || e.Limit != 10000 || out.Len() != 0 || calls != 2 {
		t.Errorf("err = %+v after %d calls, wrote %q", e, calls, out.String())
	}
}

type fullDisk struct{}

var errDisk = errors.New("no space left")

func (fullDisk) Write([]byte) (int, error) { return 0, errDisk }

func TestStreamCannotWrite(t *testing.T) {
	c := streamClient(t, Options{}, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "x") })
	if err := c.Stream(t.Context(), "/export", nil, "text/plain", fullDisk{}); !errors.Is(err, errDisk) {
		t.Errorf("err = %v", err)
	}
}

type slowWriter struct{ pause time.Duration }

func (s slowWriter) Write(b []byte) (int, error) {
	time.Sleep(s.pause)
	return len(b), nil
}

// A slow reader of the export (less, a paused pipe) isn't Vora stalling.
func TestStreamSlowWriter(t *testing.T) {
	c := streamClient(t, Options{StallTimeout: 30 * time.Millisecond}, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat("x", 100<<10))
	})
	if err := c.Stream(t.Context(), "/export", nil, "text/plain", slowWriter{80 * time.Millisecond}); err != nil {
		t.Errorf("err = %v", err)
	}
}

// Another kind of answer, a proxy's page, isn't the export.
func TestStreamWrongType(t *testing.T) {
	c := streamClient(t, Options{}, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<html>Sign in</html>") })
	var out bytes.Buffer
	var e *Error
	if err := c.Stream(t.Context(), "/export", nil, "text/csv", &out); !errors.As(err, &e) || e.Code != "http_error" || out.Len() != 0 {
		t.Errorf("err = %v, wrote %q", err, out.String())
	}
}
