package follow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/channel"
)

// PreviewOptions configure Preview. Read, Dial and Topic are required.
type PreviewOptions struct {
	// Read is GET …/rules/:id/preview: the preview, and Vora's JSON of it.
	Read func(ctx context.Context) (*api.RulePreview, []byte, error)
	// Proposed, when set, is whether the rule is still proposed. Asked
	// when the socket can't be joined: a rule activated or retired
	// mid-run leaves its preview running for good.
	Proposed func(ctx context.Context) (bool, error)
	// Dial opens the socket, passing onPush as channel.Options.OnPush.
	Dial func(ctx context.Context, onPush func(channel.Push)) (*channel.Conn, error)
	// URL names the socket in the error when it never opens.
	URL string
	// Topic is rule_preview:<org>/<workspace>/<rule id>.
	Topic string
	// Preview, when set, is told the preview when first read and on each
	// change pushed, never one older than the last told.
	Preview func(api.RulePreview)
	// Reconnecting and RetryingREST are as in Options.
	Reconnecting func(in time.Duration, cause error)
	RetryingREST func(in time.Duration, cause error)
	// Sleep waits between tries; nil is api.Sleep.
	Sleep func(ctx context.Context, d time.Duration) error
}

// Preview follows a rule's preview on the socket until the present
// wording's run ended (done or failed), or Vora says it ended, or the
// rule stopped being proposed, and returns it with Vora's JSON of it. Errors
// are those of Run.
func Preview(ctx context.Context, o PreviewOptions) (*api.RulePreview, []byte, error) {
	if o.Read == nil || o.Dial == nil || o.Topic == "" {
		return nil, nil, errors.New("follow: Read, Dial and Topic are required")
	}
	if o.Sleep == nil {
		o.Sleep = api.Sleep
	}
	w := &previewer{o: o, f: &follower{o: Options{Sleep: o.Sleep, RetryingREST: o.RetryingREST}}}
	return w.run(ctx)
}

type previewer struct {
	o    PreviewOptions
	f    *follower
	last *api.RulePreview // The last told.
}

// read is the preview over REST, retrying passing failures.
func (w *previewer) read(ctx context.Context) (p *api.RulePreview, raw []byte, err error) {
	err = w.f.retryREST(ctx, func() error {
		var err error
		p, raw, err = w.o.Read(ctx)
		return err
	})
	return p, raw, err
}

// tell passes p on, unless it is the last told again or older: the same
// run, fewer judged.
func (w *previewer) tell(p api.RulePreview) {
	if l := w.last; l != nil && l.State == p.State && l.Current == p.Current &&
		(p.Evaluated < l.Evaluated || p.Evaluated == l.Evaluated && p.Resolves == l.Resolves && p.NearMisses == l.NearMisses) {
		return
	}
	w.last = &p
	if w.o.Preview != nil {
		w.o.Preview(p)
	}
}

func (w *previewer) run(ctx context.Context) (*api.RulePreview, []byte, error) {
	p, raw, err := w.read(ctx)
	if err != nil {
		return nil, nil, err
	}
	w.tell(*p)
	if p.Settled() {
		return p, raw, nil
	}
	backoff, attempts, everOpened := time.Second, 0, false
	for {
		end, opened, retry, err := w.session(ctx)
		if !retry {
			if err != nil {
				return nil, nil, err
			}
			return end.p, end.raw, nil
		}
		if !opened {
			// A refused connect may be a revoked token, or the preview
			// may have ended meanwhile: REST says, before any wait.
			p, raw, perr := w.o.Read(ctx)
			if perr != nil && !passing(perr) {
				return nil, nil, perr
			}
			if perr == nil && p.Settled() {
				w.tell(*p)
				return p, raw, nil
			}
			if perr == nil && w.o.Proposed != nil {
				proposed, rerr := w.o.Proposed(ctx)
				if rerr != nil && !passing(rerr) {
					return nil, nil, rerr
				}
				if rerr == nil && !proposed {
					return p, raw, nil
				}
			}
		}
		if opened {
			everOpened, attempts, backoff = true, 0, time.Second
		} else if !everOpened {
			attempts++
			if attempts >= maxFirstAttempts {
				return nil, nil, &NeverOpenedError{URL: w.o.URL, Err: err}
			}
		}
		if w.o.Reconnecting != nil {
			w.o.Reconnecting(backoff, err)
		}
		if err := w.o.Sleep(ctx, backoff); err != nil {
			return nil, nil, err
		}
		backoff = min(backoff*2, backoffMax)
	}
}

// ending is a preview as the follow ended on it.
type ending struct {
	p   *api.RulePreview
	raw []byte
}

// session is one socket: connect, join, read REST to close the gap, then
// stream until ended. retry asks for another try.
func (w *previewer) session(ctx context.Context) (end ending, opened, retry bool, err error) {
	q := &queue{signal: make(chan struct{}, 1)}
	conn, err := w.o.Dial(ctx, q.add)
	if err != nil {
		if ctx.Err() != nil {
			return end, false, false, ctx.Err()
		}
		return end, false, true, err
	}
	defer func() { _ = conn.Close() }()
	if err := conn.Join(ctx, w.o.Topic, nil); err != nil {
		var je *channel.JoinError
		switch {
		case ctx.Err() != nil:
			return end, false, false, ctx.Err()
		case errors.Is(err, channel.ErrRevoked), errors.As(err, &je) && !errors.Is(err, channel.ErrDropped):
			return end, false, false, err
		}
		return end, false, true, err
	}
	p, raw, err := w.read(ctx)
	if err != nil {
		return end, true, false, err
	}
	w.tell(*p)
	if p.Settled() {
		return ending{p, raw}, true, false, nil
	}
	for {
		select {
		case <-ctx.Done():
			return end, true, false, ctx.Err()
		case <-q.signal:
			if e, done, err := w.handle(ctx, q.take()); done {
				return e, true, false, err
			}
		case <-conn.Done():
			if e, done, err := w.handle(ctx, q.take()); done {
				return e, true, false, err
			}
			err := conn.Err()
			switch {
			case ctx.Err() != nil:
				return end, true, false, ctx.Err()
			case errors.Is(err, channel.ErrRevoked):
				return end, true, false, err
			}
			return end, true, true, err
		}
	}
}

// handle tells what the pushes say; done means the follow is over.
func (w *previewer) handle(ctx context.Context, pushes []channel.Push) (ending, bool, error) {
	for _, push := range pushes {
		switch push.Event {
		case "preview":
			var p api.RulePreview
			if json.Unmarshal(push.Payload, &p) == nil {
				w.tell(p)
			}
		case "ended":
			e, err := w.ended(ctx, push.Payload)
			return e, true, err
		case "access_lost":
			var e struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal(push.Payload, &e); err != nil {
				return ending{}, true, fmt.Errorf("follow: access_lost isn't the JSON expected: %w", err)
			}
			return ending{}, true, &AccessLostError{Code: e.Error.Code, Subject: "rule"}
		}
	}
	return ending{}, false, nil
}

// ended reads the preview as it ended. When REST still reads it running
// but the push says it finished, the push is the answer.
func (w *previewer) ended(ctx context.Context, payload json.RawMessage) (ending, error) {
	p, raw, err := w.read(ctx)
	if err != nil {
		return ending{}, err
	}
	var pushed struct {
		Preview json.RawMessage `json:"preview"`
	}
	var pp api.RulePreview
	if !p.Over() && json.Unmarshal(payload, &pushed) == nil && json.Unmarshal(pushed.Preview, &pp) == nil && pp.Over() {
		p, raw = &pp, pushed.Preview
	}
	w.tell(*p)
	return ending{p, raw}, nil
}
