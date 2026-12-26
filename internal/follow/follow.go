// Package follow is the logic of `vora scans follow`: the scan and its
// findings over REST, then live changes over the scan's channel,
// reconnecting and filling the gap when the socket drops, until the scan
// ends. It prints nothing itself: what happens goes to the caller's
// functions.
package follow

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/channel"
)

const (
	// backoffMax caps the wait between reconnects.
	backoffMax = 30 * time.Second
	// maxFirstAttempts is how many times to try a socket that never opened,
	// or a REST call failing in a row.
	maxFirstAttempts = 5
)

// ErrNeverOpened matches the error Run returns when the socket never
// opened after 5 attempts.
var ErrNeverOpened = errors.New("this Vora may not support following yet")

// ErrUnconfirmed is returned with the scan as Vora pushed it when Vora said
// it ended but REST kept answering that it runs: the push doesn't say what
// the scan reviewed, and the findings read may not be all.
var ErrUnconfirmed = errors.New("the scan ended, but Vora still answers that it is running")

// NeverOpenedError is the error Run returns when the socket never opened.
type NeverOpenedError struct {
	URL string
	Err error
}

func (e *NeverOpenedError) Error() string {
	return "couldn't open the live stream at " + e.URL + "; this Vora may not support following yet"
}

// Is makes a NeverOpenedError match ErrNeverOpened.
func (e *NeverOpenedError) Is(target error) bool { return target == ErrNeverOpened }

// Unwrap returns the last attempt's error.
func (e *NeverOpenedError) Unwrap() error { return e.Err }

// AccessLostError is Vora ending the stream for lost access.
type AccessLostError struct {
	Code string
	// Subject is what is followed, as Vora's messages name it: "scan"
	// when empty.
	Subject string
}

func (e *AccessLostError) Error() string {
	switch e.Code {
	case "unauthorized":
		return "Vora closed the stream: the token was revoked"
	case "token_expired":
		return "Vora closed the stream: the token has expired"
	case "forbidden":
		return "Vora closed the stream: this token may no longer read this workspace"
	}
	return "Vora closed the stream: the " + cmp.Or(e.Subject, "scan") + " is out of this token's reach"
}

// Is matches channel.ErrRevoked for unauthorized and token_expired,
// api.ErrForbidden for forbidden, and api.ErrNotFound otherwise.
func (e *AccessLostError) Is(target error) bool {
	switch e.Code {
	case "unauthorized", "token_expired":
		return target == channel.ErrRevoked
	case "forbidden":
		return target == api.ErrForbidden
	}
	return target == api.ErrNotFound
}

// REST reads the scan over Vora's REST API.
type REST interface {
	// Scan is the scan followed.
	Scan(ctx context.Context) (*api.Scan, error)
	// Findings are the scan's findings, oldest first.
	Findings(ctx context.Context) ([]api.Finding, error)
}

// Options configure Run. REST, Dial and Topic are required.
type Options struct {
	REST REST
	// Dial opens the socket, passing onPush as channel.Options.OnPush.
	Dial func(ctx context.Context, onPush func(channel.Push)) (*channel.Conn, error)
	// URL names the socket in the error when it never opens.
	URL string
	// Topic is the scan's channel: scan:<org>/<workspace>/<scan id>.
	Topic string
	// Scan, when set, is told the scan when it is first read, on each
	// change pushed, and as it ended when its status changed.
	Scan func(api.Scan)
	// Finding, when set, is told each finding once, oldest first, and
	// again whenever its status changes.
	Finding func(api.Finding)
	// Reconnecting, when set, is told the socket dropped or couldn't
	// open, why, and how long until the next try.
	Reconnecting func(in time.Duration, cause error)
	// RetryingREST, when set, is told a REST call failed, why, and how long
	// until the next try.
	RetryingREST func(in time.Duration, cause error)
	// Sleep waits between tries; nil is api.Sleep.
	Sleep func(ctx context.Context, d time.Duration) error
}

// Run follows the scan until it ends, and returns it as it ended.
// Otherwise it returns ctx's error when ctx ends, or:
//   - ErrUnconfirmed, with the scan;
//   - an *AccessLostError when Vora ends the stream for lost access;
//   - the *channel.JoinError of a refused join;
//   - the *api.Error of a REST answer not worth retrying: after a failed
//     connect, REST is asked whether the token still works;
//   - a *NeverOpenedError after 5 failed attempts, if the socket never
//     opened; once it has, it is retried forever.
//
// Network errors, 5xx and 429 from REST, and dropped sockets are retried
// with a backoff of 1, 2, 4 … 30 s.
func Run(ctx context.Context, o Options) (*api.Scan, error) {
	if o.REST == nil || o.Dial == nil || o.Topic == "" {
		return nil, errors.New("follow: REST, Dial and Topic are required")
	}
	if o.Sleep == nil {
		o.Sleep = api.Sleep
	}
	f := &follower{o: o, seen: map[string]told{}}
	return f.run(ctx)
}

type follower struct {
	o          Options
	seen       map[string]told // By finding id.
	lastStatus string          // The scan's last status told.
}

// told is a finding as it was last told: its status, and since when.
type told struct {
	status string
	since  time.Time // Zero when unknown.
}

// since is when a finding took its status, if it says.
func since(fd api.Finding) time.Time {
	at, _ := time.Parse(time.RFC3339Nano, cmp.Or(fd.StatusChangedAt, fd.InsertedAt))
	return at
}

func (f *follower) run(ctx context.Context) (*api.Scan, error) {
	s, err := f.readScan(ctx)
	if err != nil {
		return nil, err
	}
	f.tellScan(*s)
	if err := f.fill(ctx); err != nil {
		return nil, err
	}
	if s.Over() {
		return s, nil
	}

	backoff, attempts, everOpened := time.Second, 0, false
	for {
		res, opened, retry, err := f.session(ctx)
		if !retry {
			return res, err
		}
		if !opened {
			// A refused or failed connect may be a revoked token, or the
			// scan may have ended meanwhile: REST says, before any wait.
			s, perr := f.o.REST.Scan(ctx)
			if perr != nil && !passing(perr) {
				return nil, perr
			}
			if perr == nil && s.Over() {
				return f.finish(ctx, s)
			}
		}
		if opened {
			everOpened, attempts, backoff = true, 0, time.Second
		} else if !everOpened {
			attempts++
			if attempts >= maxFirstAttempts {
				return nil, &NeverOpenedError{URL: f.o.URL, Err: err}
			}
		}
		if f.o.Reconnecting != nil {
			f.o.Reconnecting(backoff, err)
		}
		if err := f.o.Sleep(ctx, backoff); err != nil {
			return nil, err
		}
		backoff = min(backoff*2, backoffMax)
	}
}

func (f *follower) readScan(ctx context.Context) (*api.Scan, error) {
	var s *api.Scan
	err := f.retryREST(ctx, func() error {
		var err error
		s, err = f.o.REST.Scan(ctx)
		return err
	})
	return s, err
}

// retryREST runs call until it succeeds, fails for good, or fails
// maxFirstAttempts times in a row.
func (f *follower) retryREST(ctx context.Context, call func() error) error {
	backoff := time.Second
	for attempt := 1; ; attempt++ {
		err := call()
		if err == nil || !passing(err) || attempt >= maxFirstAttempts {
			return err
		}
		if f.o.RetryingREST != nil {
			f.o.RetryingREST(backoff, err)
		}
		if err := f.o.Sleep(ctx, backoff); err != nil {
			return err
		}
		backoff = min(backoff*2, backoffMax)
	}
}

// fill reads the scan's findings and tells what is new or changed,
// retrying passing failures.
func (f *follower) fill(ctx context.Context) error {
	return f.retryREST(ctx, func() error {
		fs, err := f.o.REST.Findings(ctx)
		if err != nil {
			return err
		}
		for _, fd := range fs {
			f.tellFinding(fd)
		}
		return nil
	})
}

// tellFinding tells a finding new, or whose status changed since it was
// last told; an older one (a push that waited while REST was read) is
// stale.
func (f *follower) tellFinding(fd api.Finding) {
	now := told{fd.Status, since(fd)}
	last, ok := f.seen[fd.ID]
	if fd.ID == "" || ok && (last.status == now.status || now.since.Before(last.since)) {
		return
	}
	f.seen[fd.ID] = now
	if f.o.Finding != nil {
		f.o.Finding(fd)
	}
}

func (f *follower) tellScan(s api.Scan) {
	f.lastStatus = s.Status
	if f.o.Scan != nil {
		f.o.Scan(s)
	}
}

// finish reads the scan and its findings over REST once more after
// ended, and returns the scan as it ended: REST's, waiting a little for
// REST to know it ended; else the pushed one, if it says how, as
// ErrUnconfirmed.
func (f *follower) finish(ctx context.Context, pushed *api.Scan) (*api.Scan, error) {
	s, err := f.readEnded(ctx)
	if err != nil {
		return nil, err
	}
	if err := f.fill(ctx); err != nil {
		return nil, err
	}
	var unconfirmed error
	if !s.Over() {
		if pushed.Status == "" {
			return nil, errors.New("follow: Vora ended the stream, but the scan isn't over")
		}
		s, unconfirmed = pushed, ErrUnconfirmed
	}
	if s.Status != f.lastStatus {
		f.tellScan(*s)
	}
	return s, unconfirmed
}

// readEnded reads the scan until REST knows it ended, maxFirstAttempts
// times at most.
func (f *follower) readEnded(ctx context.Context) (*api.Scan, error) {
	backoff := time.Second
	for attempt := 1; ; attempt++ {
		s, err := f.readScan(ctx)
		if err != nil || s.Over() || attempt >= maxFirstAttempts {
			return s, err
		}
		if err := f.o.Sleep(ctx, backoff); err != nil {
			return nil, err
		}
		backoff = min(backoff*2, backoffMax)
	}
}

// passing reports whether a REST error may pass: the network, 5xx, 429.
func passing(err error) bool {
	var e *api.Error
	if !errors.As(err, &e) {
		return false
	}
	return e.Code == "network" || e.Status >= 500 || e.Status == http.StatusTooManyRequests
}

// queue holds pushes from the read goroutine until the main one takes
// them.
type queue struct {
	mu     sync.Mutex
	pushes []channel.Push
	signal chan struct{}
}

func (q *queue) add(p channel.Push) {
	q.mu.Lock()
	q.pushes = append(q.pushes, p)
	q.mu.Unlock()
	select {
	case q.signal <- struct{}{}:
	default:
	}
}

func (q *queue) take() []channel.Push {
	q.mu.Lock()
	defer q.mu.Unlock()
	p := q.pushes
	q.pushes = nil
	return p
}

// session is one socket: connect, join, close the gap, stream. It ends
// the follow (retry false) with the scan as it ended or an error, or asks
// for another try; opened says whether it joined.
func (f *follower) session(ctx context.Context) (end *api.Scan, opened, retry bool, err error) {
	q := &queue{signal: make(chan struct{}, 1)}
	conn, err := f.o.Dial(ctx, q.add)
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, false, ctx.Err()
		}
		return nil, false, true, err
	}
	defer func() { _ = conn.Close() }()
	if err := conn.Join(ctx, f.o.Topic, nil); err != nil {
		var je *channel.JoinError
		switch {
		case ctx.Err() != nil:
			return nil, false, false, ctx.Err()
		case errors.Is(err, channel.ErrRevoked), errors.As(err, &je) && !errors.Is(err, channel.ErrDropped):
			return nil, false, false, err
		}
		return nil, false, true, err
	}
	if err := f.fill(ctx); err != nil {
		if ctx.Err() != nil {
			return nil, true, false, ctx.Err()
		}
		return nil, true, false, err
	}
	for {
		select {
		case <-ctx.Done():
			return nil, true, false, ctx.Err()
		case <-q.signal:
			if s, done, err := f.handle(ctx, q.take()); done {
				return s, true, false, err
			}
		case <-conn.Done():
			if s, done, err := f.handle(ctx, q.take()); done {
				return s, true, false, err
			}
			err := conn.Err()
			switch {
			case ctx.Err() != nil:
				return nil, true, false, ctx.Err()
			case errors.Is(err, channel.ErrRevoked):
				return nil, true, false, err
			}
			return nil, true, true, err
		}
	}
}

// handle tells what the pushes say; done means the follow is over.
func (f *follower) handle(ctx context.Context, pushes []channel.Push) (*api.Scan, bool, error) {
	for _, p := range pushes {
		switch p.Event {
		case "scan":
			var s api.Scan
			if json.Unmarshal(p.Payload, &s) == nil {
				f.tellScan(s)
			}
		case "finding":
			var fd api.Finding
			if json.Unmarshal(p.Payload, &fd) == nil {
				f.tellFinding(fd)
			}
		case "ended":
			var e struct {
				Scan api.Scan `json:"scan"`
			}
			if err := json.Unmarshal(p.Payload, &e); err != nil {
				return nil, true, fmt.Errorf("follow: the end of the scan isn't the JSON expected: %w", err)
			}
			s, err := f.finish(ctx, &e.Scan)
			return s, true, err
		case "access_lost":
			var e struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			_ = json.Unmarshal(p.Payload, &e)
			return nil, true, &AccessLostError{Code: e.Error.Code}
		}
	}
	return nil, false, nil
}
