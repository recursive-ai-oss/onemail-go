package imap

import (
	"context"
	"fmt"
	"iter"
	"sync"
	"time"
)

type idleConfig struct{ renew time.Duration }

// IdleOption changes how Idle waits.
type IdleOption func(*idleConfig)

// WithIdleRenewal sets how often IDLE is ended and started again, so that the
// server does not give up on the client. Default 29 minutes (RFC 2177).
func WithIdleRenewal(d time.Duration) IdleOption { return func(c *idleConfig) { c.renew = d } }

// Idle waits for the server to report changes and yields them as they arrive,
// the Mailbox already updated (RFC 2177). It ends when ctx is done or when the
// loop is left: either way it sends DONE and reads the completion, and the
// client stays usable; ending through ctx is not an error. While it runs other
// commands fail with ErrBusy.
//
// The read timeout does not apply while idling. Once DONE is sent the server
// has that long to answer before the connection is closed.
func (c *Client) Idle(ctx context.Context, opts ...IdleOption) iter.Seq2[Event, error] {
	return func(yield func(Event, error) bool) {
		if c.busy {
			yield(Event{}, ErrBusy)
			return
		}
		cfg := idleConfig{renew: 29 * time.Minute}
		for _, o := range opts {
			o(&cfg)
		}
		if err := c.need("IDLE"); err != nil {
			yield(Event{}, err)
			return
		}
		var events []Event
		c.busy, c.capture = true, &events
		defer func() { c.busy, c.capture = false, nil }()
		stopped, bye := false, false
		deliver := func() {
			for _, e := range events {
				bye = bye || e.Kind == EventBye
				if !stopped && !yield(e, nil) {
					stopped = true
				}
			}
			events = events[:0]
		}
		for !stopped && ctx.Err() == nil {
			err := c.idleOnce(ctx, cfg.renew, deliver, &stopped)
			if err != nil {
				// After BYE the server closing the connection is expected.
				if !stopped && !bye {
					yield(Event{}, err)
				}
				return
			}
		}
	}
}

// idleOnce runs one IDLE command, until ctx is done, the consumer stops or it
// is time to renew.
func (c *Client) idleOnce(ctx context.Context, renew time.Duration, deliver func(), stopped *bool) error {
	// The reads are not tied to ctx: cancelling one would leave the stream in
	// the middle of a response. DONE ends them instead.
	bg := context.WithoutCancel(ctx)
	conn := c.c
	if ctx.Err() != nil {
		return nil
	}
	refused, err := conn.IdleStart(bg)
	if err != nil {
		return err
	}
	if refused != nil {
		return &CommandError{"IDLE", refused}
	}
	tag := conn.idleTag
	conn.idleTag = ""

	timeout := conn.cfg.wire.ReadTimeout
	if timeout == 0 {
		timeout = 2 * time.Minute
	}
	wait := time.Duration(0) // no limit
	if renew > 0 && timeout > 0 {
		wait = renew + timeout
	}
	conn.w.SetReadTimeout(wait)
	defer conn.w.SetReadTimeout(timeout)

	var (
		mu       sync.Mutex
		sent     bool
		finished bool
		killer   *time.Timer
	)
	done := func() {
		mu.Lock()
		defer mu.Unlock()
		if sent || finished {
			return
		}
		sent = true
		// The server may be silent for a long time now that reads wait for
		// it, so an answer to DONE is timed here.
		if timeout > 0 {
			killer = time.AfterFunc(timeout, func() { conn.Close() })
		}
		// A failure to write shows up as a failure of the read.
		_ = conn.writeDone(bg)
	}
	stopAfter := context.AfterFunc(ctx, done)
	var renewal *time.Timer
	if renew > 0 {
		renewal = time.AfterFunc(renew, done)
	}
	defer func() {
		stopAfter()
		if renewal != nil {
			renewal.Stop()
		}
		mu.Lock()
		defer mu.Unlock()
		finished = true
		if killer != nil {
			killer.Stop()
		}
	}()

	for {
		deliver()
		if *stopped {
			done()
		}
		res, err := conn.ReadResponse(bg)
		if err != nil {
			deliver()
			return err
		}
		if res.Kind == Tagged && res.Tag == tag {
			deliver()
			if res.Status != "OK" {
				return &CommandError{"IDLE", res}
			}
			mu.Lock()
			asked := sent
			mu.Unlock()
			if !asked {
				// The server ended IDLE of its own accord; starting again at
				// once could spin.
				return fmt.Errorf("%w: the server ended IDLE by itself", ErrViolation)
			}
			return nil
		}
	}
}
