package inventory

import (
	"context"
	"errors"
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
