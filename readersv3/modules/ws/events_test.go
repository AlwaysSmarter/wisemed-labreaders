package ws

import (
	"context"
	"testing"
	"time"
)

func TestEventProbeRequiresRoutingConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		payload    map[string]interface{}
		fail       bool
	}{
		{"delivered", "command_ack", map[string]interface{}{"routed_type": "event", "recipients": float64(1)}, false},
		{"offline", "command_ack", map[string]interface{}{"routed_type": "event", "recipients": float64(0)}, true},
		{"denied", "error", map[string]interface{}{"message": "event forbidden"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &Module{connected: true, sendCh: make(chan Envelope, 1), pending: map[string]chan Envelope{}}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- m.ProbeEventToConnection(ctx, "browser") }()
			msg := <-m.sendCh
			if msg.Type != "event" || msg.Target.ConnectionID != "browser" {
				t.Fatal(msg)
			}
			select {
			case <-done:
				t.Fatal("queueing must not count as delivery")
			default:
			}
			m.handleIncoming(Envelope{Type: tc.kind, CorrelationID: msg.RequestID, Payload: tc.payload})
			if err := <-done; (err != nil) != tc.fail {
				t.Fatalf("unexpected result %v", err)
			}
		})
	}
}
