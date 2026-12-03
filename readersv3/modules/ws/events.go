package ws

import (
	"context"
	"errors"
)

// PublishEventToConnection uses normal WSM routing and the device's provisioned
// route:event permission. Callers must derive connectionID from an attested
// principal; the method never broadcasts or modifies authentication/scopes.
func (m *Module) PublishEventToConnection(connectionID string, payload map[string]interface{}) error {
	if connectionID == "" {
		return errors.New("event target connection is required")
	}
	return m.send(Envelope{Type: "event", RequestID: m.nextRequestID(), Target: &Target{Mode: "connection", ConnectionID: connectionID}, Payload: payload})
}

// ProbeEventToConnection verifies the server routing ACK, not merely the local
// send queue. It does not claim that the browser has processed the frame.
func (m *Module) ProbeEventToConnection(ctx context.Context, connectionID string) error {
	reply, err := m.Exchange(ctx, Envelope{Type: "event", Target: &Target{Mode: "connection", ConnectionID: connectionID}, Payload: map[string]interface{}{"event": "ecard.subscription_probe"}})
	if err != nil {
		return err
	}
	if n, ok := reply["recipients"].(float64); !ok || n != 1 {
		return errors.New("WSM event route did not confirm one recipient")
	}
	return nil
}
