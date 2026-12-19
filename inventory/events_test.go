package inventory

import (
	"context"
	"errors"
	"testing"
	"time"
)

type eventSourceFunc func(context.Context, uint64, int) ([]DeviceEvent, error)

func (f eventSourceFunc) ReadDeviceEvents(ctx context.Context, after uint64, limit int) ([]DeviceEvent, error) {
	return f(ctx, after, limit)
}

func TestDeviceEventResume(t *testing.T) {
	ctx := context.Background()
	entries := []DeviceEvent{
		{Sequence: 1, DeviceID: "example-device", Kind: "observed", At: time.Unix(1, 0)},
		{Sequence: 2, DeviceID: "example-device", Kind: "updated", At: time.Unix(2, 0)},
	}
	source := eventSourceFunc(func(_ context.Context, after uint64, limit int) ([]DeviceEvent, error) {
		for _, e := range entries {
			if e.Sequence > after {
				return []DeviceEvent{e}, nil
			}
		}
		return nil, nil
	})
	first, err := ReadEventPage(ctx, source, 0, 1)
	if err != nil || len(first.Events) != 1 || first.Next != 1 {
		t.Fatalf("first: %+v %v", first, err)
	}
	second, err := ReadEventPage(ctx, source, first.Next, 1)
	if err != nil || len(second.Events) != 1 || second.Next != 2 {
		t.Fatalf("second: %+v %v", second, err)
	}
	empty, err := ReadEventPage(ctx, source, second.Next, 1)
	if err != nil || empty.Events == nil || len(empty.Events) != 0 || empty.Next != 2 {
		t.Fatalf("empty: %+v %v", empty, err)
	}
	bad := eventSourceFunc(func(context.Context, uint64, int) ([]DeviceEvent, error) { return entries, nil })
	if page, err := ReadEventPage(ctx, bad, 1, 2); err == nil || page.Events != nil {
		t.Fatalf("invalid batch: %+v %v", page, err)
	}
	if _, err := ReadEventPage(ctx, nil, 0, 1); !errors.Is(err, ErrEventSourceUnavailable) {
		t.Fatalf("missing source: %v", err)
	}
}

func TestEventLogPublicationAndWatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	log, err := NewEventLog(2)
	if err != nil {
		t.Fatal(err)
	}
	publish := func() {
		t.Helper()
		_, err := log.Publish(ctx, DeviceEvent{DeviceID: "example-device", Kind: "observed", At: time.Unix(1, 0)})
		if err != nil {
			t.Fatal(err)
		}
	}
	publish()
	first, err := ReadEventPage(ctx, log, 0, 1)
	if err != nil || first.Next != 1 {
		t.Fatalf("first page: %+v %v", first, err)
	}
	done := make(chan error, 1)
	go func() {
		page, err := log.Watch(ctx, first.Next, 1)
		if err == nil && (page.Next != 2 || len(page.Events) != 1) {
			err = errors.New("watch returned wrong page")
		}
		done <- err
	}()
	publish()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	publish()
	if _, err := ReadEventPage(ctx, log, 0, 2); !errors.Is(err, ErrEventCursor) {
		t.Fatalf("evicted cursor: %v", err)
	}
	retained, err := ReadEventPage(ctx, log, 1, 2)
	if err != nil || retained.Next != 3 || len(retained.Events) != 2 {
		t.Fatalf("retained page: %+v %v", retained, err)
	}
	cancel()
	if _, err := log.Watch(ctx, 3, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled watch: %v", err)
	}
}
