package inventory

import (
	"context"
	"errors"
	"sync"
	"time"
)

// DeviceEvent is a device observation in one explicitly selected event stream.
type DeviceEvent struct {
	Sequence uint64    `json:"sequence"`
	DeviceID string    `json:"device_id"`
	Kind     string    `json:"kind"`
	At       time.Time `json:"at"`
}

// EventSource returns an ordered page strictly after the cursor. An expired
// cursor or a stream discontinuity must be returned as an error by the source.
type EventSource interface {
	ReadDeviceEvents(ctx context.Context, after uint64, limit int) ([]DeviceEvent, error)
}

// EventPage gives the consumer a checkpoint to persist after processing a page.
type EventPage struct {
	Events []DeviceEvent `json:"events"`
	Next   uint64        `json:"next"`
}

var ErrEventSourceUnavailable = errors.New("device event source unavailable")

// ReadEventPage validates a complete batch before advancing the cursor. The
// cursor belongs to one source and must not be reused across streams.
func ReadEventPage(ctx context.Context, source EventSource, after uint64, limit int) (EventPage, error) {
	if err := ctx.Err(); err != nil {
		return EventPage{}, err
	}
	if limit < 1 || limit > 1000 {
		return EventPage{}, errors.New("device event page limit must be between 1 and 1000")
	}
	if source == nil {
		return EventPage{}, ErrEventSourceUnavailable
	}
	events, err := source.ReadDeviceEvents(ctx, after, limit)
	if err != nil {
		return EventPage{}, err
	}
	if len(events) > limit {
		return EventPage{}, errors.New("device event source exceeded page limit")
	}
	next := after
	for _, event := range events {
		if event.Sequence <= next || event.DeviceID == "" || event.Kind == "" || event.At.IsZero() {
			return EventPage{}, errors.New("invalid or out-of-order device event")
		}
		next = event.Sequence
	}
	if err := ctx.Err(); err != nil {
		return EventPage{}, err
	}
	return EventPage{Events: append([]DeviceEvent{}, events...), Next: next}, nil
}

var ErrEventCursor = errors.New("device event cursor outside retained stream")

// EventLog is an in-memory publisher and event source with bounded retention.
// Cursors are valid only for the lifetime of this log.
type EventLog struct {
	mu      sync.Mutex
	ring    []DeviceEvent
	last    uint64
	changed chan struct{}
}

func NewEventLog(capacity int) (*EventLog, error) {
	if capacity < 1 || capacity > 10000 {
		return nil, errors.New("device event retention must be between 1 and 10000")
	}
	return &EventLog{ring: make([]DeviceEvent, capacity), changed: make(chan struct{})}, nil
}

// Publish assigns the next sequence. Callers supply only observed event data.
func (l *EventLog) Publish(ctx context.Context, event DeviceEvent) (DeviceEvent, error) {
	if event.Sequence != 0 || event.DeviceID == "" || event.Kind == "" || event.At.IsZero() {
		return DeviceEvent{}, errors.New("invalid device event")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return DeviceEvent{}, err
	}
	if len(l.ring) == 0 || l.last == ^uint64(0) {
		return DeviceEvent{}, errors.New("device event log cannot accept publication")
	}
	l.last++
	event.Sequence = l.last
	event.At = event.At.UTC()
	l.ring[(l.last-1)%uint64(len(l.ring))] = event
	close(l.changed)
	l.changed = make(chan struct{})
	return event, nil
}

func (l *EventLog) ReadDeviceEvents(ctx context.Context, after uint64, limit int) ([]DeviceEvent, error) {
	events, _, err := l.read(ctx, after, limit)
	return events, err
}

// Watch waits until a page is available, the cursor expires, or ctx ends.
func (l *EventLog) Watch(ctx context.Context, after uint64, limit int) (EventPage, error) {
	for {
		events, changed, err := l.read(ctx, after, limit)
		if err != nil {
			return EventPage{}, err
		}
		if len(events) > 0 {
			return EventPage{Events: events, Next: events[len(events)-1].Sequence}, nil
		}
		select {
		case <-ctx.Done():
			return EventPage{}, ctx.Err()
		case <-changed:
		}
	}
}

func (l *EventLog) read(ctx context.Context, after uint64, limit int) ([]DeviceEvent, <-chan struct{}, error) {
	if limit < 1 || limit > 1000 {
		return nil, nil, errors.New("device event page limit must be between 1 and 1000")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	capacity := uint64(len(l.ring))
	if capacity == 0 {
		return nil, nil, ErrEventSourceUnavailable
	}
	if after > l.last || l.last-after > capacity {
		return nil, nil, ErrEventCursor
	}
	count := min(uint64(limit), l.last-after)
	events := make([]DeviceEvent, count)
	for i := range events {
		events[i] = l.ring[(after+uint64(i))%capacity]
	}
	return events, l.changed, nil
}
