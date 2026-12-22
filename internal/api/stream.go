package api

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"time"
)

var errStalled = errors.New("the answer stalled")

// Stream copies the answer to GET path to w as it arrives, however long
// it is, when it is of mediaType. It retries as Get does until the first
// byte; an answer that doesn't start in time, or is cut short, is an
// *Error with code "incomplete".
func (c *Client) Stream(ctx context.Context, path string, q Query, mediaType string, w io.Writer) error {
	_, err := c.do(ctx, http.MethodGet, path, q, func(u *url.URL) (*reply, []byte, error) {
		return c.pour(ctx, u, mediaType, w)
	})
	return err
}

// pour is one try of a Stream: a 2xx body goes to w, any other is
// returned.
func (c *Client) pour(ctx context.Context, u *url.URL, mediaType string, w io.Writer) (*reply, []byte, error) {
	sctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stall := time.AfterFunc(c.o.HeaderTimeout, func() { cancel(errStalled) })
	defer stall.Stop()

	req, err := c.request(sctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, nil, err
	}
	start := time.Now()
	resp, err := c.http.Do(req)
	if err != nil {
		c.o.Logger.Debug("request failed", "method", req.Method, "path", u.Path, "took", time.Since(start), "error", err)
		return nil, nil, c.streamError(ctx, sctx, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body := &pacedReader{r: resp.Body, timer: stall, every: c.o.StallTimeout}
	r := &reply{StatusCode: resp.StatusCode, Header: resp.Header}
	if resp.StatusCode >= 300 {
		data, err := io.ReadAll(io.LimitReader(body, c.o.MaxBody))
		if err != nil {
			return nil, nil, c.streamError(ctx, sctx, err)
		}
		return r, data, nil
	}
	if got, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); got != mediaType {
		return nil, nil, &Error{Status: resp.StatusCode, Code: "http_error", Message: "Vora's answer isn't the " + mediaType + " expected"}
	}
	n, err := io.Copy(w, body)
	c.o.Logger.Debug("request", "method", req.Method, "path", u.Path, "status", resp.StatusCode, "bytes", n, "took", time.Since(start))
	switch {
	case err == nil:
		return r, nil, nil
	case body.err == nil || ctx.Err() != nil:
		return nil, nil, errors.Join(ctx.Err(), err)
	}
	message := "Vora's answer was cut short"
	if errors.Is(context.Cause(sctx), errStalled) {
		message = "the rest of Vora's answer didn't come in time"
	}
	return nil, nil, &Error{Status: resp.StatusCode, Code: "incomplete", Message: message}
}

func (c *Client) streamError(ctx, sctx context.Context, err error) error {
	if errors.Is(context.Cause(sctx), errStalled) {
		return &Error{Code: "incomplete", Message: c.origin + " didn't answer in time"}
	}
	return c.networkError(ctx, sctx, err)
}

// pacedReader gives each read every before timer goes off; the time
// between reads, spent writing, doesn't count. It keeps the error that
// ended r, which tells a broken read from a failed write.
type pacedReader struct {
	r     io.Reader
	timer *time.Timer
	every time.Duration
	err   error
}

func (p *pacedReader) Read(b []byte) (int, error) {
	p.timer.Reset(p.every)
	n, err := p.r.Read(b)
	p.timer.Stop()
	if err != nil && !errors.Is(err, io.EOF) {
		p.err = err
	}
	return n, err
}
