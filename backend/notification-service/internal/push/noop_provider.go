package push

import (
	"context"
	"log"
)

// NoopProvider logs push notifications instead of sending them.
// Use during development until a real provider (FCM/APNs) is integrated.
type NoopProvider struct{}

func NewNoopProvider() *NoopProvider {
	return &NoopProvider{}
}

func (p *NoopProvider) Send(ctx context.Context, deviceToken string, title, body string, data map[string]string) error {
	// Neither the device token nor the text is logged: the text can hold a code.
	log.Printf("[PUSH/NOOP] would send a notification: title=%q", title)
	return nil
}

func (p *NoopProvider) Name() string {
	return "noop"
}
