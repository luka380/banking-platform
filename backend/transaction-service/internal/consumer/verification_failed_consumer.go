// Package consumer reads the Kafka events of other services.
package consumer

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/segmentio/kafka-go"

	"github.com/exbanka/contract/identity"
	kafkamsg "github.com/exbanka/contract/kafka"
)

const (
	firstRetryDelay = time.Second
	maxRetryDelay   = 30 * time.Second
)

// canceller cancels a payment or transfer that still waits for its code.
type canceller interface {
	CancelUnverified(ctx context.Context, id, ownerID uint64, reason string) error
}

// VerificationFailedConsumer cancels payments and transfers whose code was wrong
// three times or has expired.
type VerificationFailedConsumer struct {
	reader     *kafka.Reader
	byService  map[string]canceller
	retryDelay time.Duration
}

func NewVerificationFailedConsumer(brokers string, payments, transfers canceller) *VerificationFailedConsumer {
	return &VerificationFailedConsumer{
		reader: kafka.NewReader(kafka.ReaderConfig{
			Brokers:     strings.Split(brokers, ","),
			Topic:       kafkamsg.TopicVerificationChallengeFailed,
			GroupID:     "transaction-service-verification-failed",
			StartOffset: kafka.FirstOffset,
		}),
		byService:  map[string]canceller{"payment": payments, "transfer": transfers},
		retryDelay: firstRetryDelay,
	}
}

func (c *VerificationFailedConsumer) handle(ctx context.Context, value []byte) error {
	var evt kafkamsg.VerificationChallengeFailedMessage
	if err := json.Unmarshal(value, &evt); err != nil {
		log.Printf("verification-failed consumer: skipping an unreadable message: %v", err)
		return nil
	}
	target := c.byService[evt.SourceService]
	if target == nil {
		return nil
	}
	reason := "the verification code was wrong too many times"
	if evt.Reason == "expired" {
		reason = "the verification code expired"
	}
	owner := identity.Caller{PrincipalType: evt.UserType, PrincipalID: int64(evt.UserID)}.OwnerID()
	return target.CancelUnverified(ctx, evt.SourceID, uint64(owner), reason)
}

// handleUntilDone repeats a message that failed, for example while the database is
// away, so no cancellation is lost.
func (c *VerificationFailedConsumer) handleUntilDone(ctx context.Context, value []byte) error {
	for delay := c.retryDelay; ; delay = min(2*delay, maxRetryDelay) {
		err := c.handle(ctx, value)
		if err == nil {
			return nil
		}
		log.Printf("verification-failed consumer: %v, trying again in %s", err, delay)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

// Start reads messages in the background until ctx ends. A message is confirmed
// only after it is handled.
func (c *VerificationFailedConsumer) Start(ctx context.Context) {
	go func() {
		for {
			msg, err := c.reader.FetchMessage(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				log.Printf("verification-failed consumer: read: %v", err)
				time.Sleep(c.retryDelay)
				continue
			}
			if err := c.handleUntilDone(ctx, msg.Value); err != nil {
				return
			}
			if err := c.reader.CommitMessages(ctx, msg); err != nil {
				log.Printf("verification-failed consumer: commit offset %d: %v", msg.Offset, err)
			}
		}
	}()
}

// Close shuts down the Kafka reader.
func (c *VerificationFailedConsumer) Close() error { return c.reader.Close() }
