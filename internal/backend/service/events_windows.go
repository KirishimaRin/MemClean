package service

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

type Event struct {
	Sequence   uint64       `json:"sequence"`
	At         time.Time    `json:"at"`
	Kind       string       `json:"kind"`
	AutoReason string       `json:"autoReason,omitempty"`
	Report     *CleanReport `json:"report,omitempty"`
	Error      string       `json:"error,omitempty"`
}

type eventHub struct {
	mu        sync.Mutex
	listeners map[chan Event]struct{}
	sequence  uint64
	closed    bool
}

// Subscribe delivers independent, bounded event streams to native Go callers.
// The returned function is idempotent. A slow reader loses the oldest event.
func Subscribe(s *BackendService) (<-chan Event, func()) {
	h := &s.events
	h.mu.Lock()
	defer h.mu.Unlock()
	ch := make(chan Event, 32)
	if h.closed || s.ctx.Err() != nil {
		close(ch)
		return ch, func() {}
	}
	if h.listeners == nil {
		h.listeners = make(map[chan Event]struct{})
	}
	h.listeners[ch] = struct{}{}
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if _, ok := h.listeners[ch]; ok {
			delete(h.listeners, ch)
			close(ch)
		}
	}
}

func (h *eventHub) publish(e Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.sequence++
	e.Sequence = h.sequence
	e.At = time.Now().UTC()
	for ch := range h.listeners {
		msg := e
		if e.Report != nil {
			report := *e.Report
			report.Result.Items = slices.Clone(report.Result.Items)
			msg.Report = &report
		}
		select {
		case ch <- msg:
		default:
			// The consumer may have drained the channel since the first select.
			select {
			case <-ch:
			default:
			}
			ch <- msg
		}
	}
}

func (h *eventHub) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for ch := range h.listeners {
		close(ch)
	}
	h.listeners = nil
}

// Watch forwards events to a MyGo page until it closes the channel or navigates away.
func (s *BackendService) Watch(ctx context.Context, stream *mygo.Channel[Event]) error {
	if s.ctx.Err() != nil {
		return ErrClosed
	}
	if stream == nil {
		return errors.New("missing event channel")
	}
	ch, off := Subscribe(s)
	defer off()
	stop := context.AfterFunc(s.ctx, stream.Close)
	defer stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case msg, ok := <-ch:
			if !ok {
				return nil
			}
			if err := stream.Send(msg); err != nil {
				if errors.Is(err, mygo.ErrChannelClosed) {
					return nil
				}
				return err
			}
		}
	}
}
