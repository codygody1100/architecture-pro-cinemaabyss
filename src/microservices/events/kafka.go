package main

import (
	"context"
	"fmt"
	"log"
	"sync/atomic"
	"time"

	"github.com/IBM/sarama"
)

var topics = []string{"movie-events", "user-events", "payment-events"}

type consumer struct{ ready atomic.Bool }

func (c *consumer) Setup(sarama.ConsumerGroupSession) error   { c.ready.Store(true); return nil }
func (c *consumer) Cleanup(sarama.ConsumerGroupSession) error { c.ready.Store(false); return nil }
func (c *consumer) ConsumeClaim(session sarama.ConsumerGroupSession, claim sarama.ConsumerGroupClaim) error {
	for {
		select {
		case <-session.Context().Done():
			return nil
		case message, ok := <-claim.Messages():
			if !ok {
				return nil
			}
			// Logging is the complete business operation in this MVP. Redelivery is possible.
			log.Printf("consumed topic=%s partition=%d offset=%d key=%s event=%s", message.Topic, message.Partition, message.Offset, message.Key, message.Value)
			session.MarkMessage(message, "")
		}
	}
}

func kafkaConfig() *sarama.Config {
	c := sarama.NewConfig()
	c.ClientID = "cinemaabyss-events"
	c.Version = sarama.V2_7_0_0
	c.Net.DialTimeout = 3 * time.Second
	c.Net.ReadTimeout = 5 * time.Second
	c.Net.WriteTimeout = 5 * time.Second
	c.Net.MaxOpenRequests = 1
	c.Metadata.Retry.Max = 2
	c.Metadata.Retry.Backoff = 250 * time.Millisecond
	c.Producer.Return.Successes = true
	c.Producer.RequiredAcks = sarama.WaitForAll
	c.Producer.Idempotent = true
	c.Producer.Retry.Max = 2
	c.Producer.Timeout = 5 * time.Second
	c.Consumer.Return.Errors = true
	c.Consumer.Offsets.Initial = sarama.OffsetOldest
	return c
}

func connectKafka(ctx context.Context, brokers []string) (sarama.Client, error) {
	deadline := time.Now().Add(60 * time.Second)
	var lastErr error
	for {
		client, err := sarama.NewClient(brokers, kafkaConfig())
		if err == nil {
			err = client.RefreshMetadata(topics...)
			if err == nil {
				return client, nil
			}
			_ = client.Close()
		}
		lastErr = err
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("Kafka startup timeout: %w", lastErr)
		}
		log.Printf("waiting_for_kafka error=%q", err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func consume(ctx context.Context, group sarama.ConsumerGroup, handler *consumer) {
	for ctx.Err() == nil {
		if err := group.Consume(ctx, topics, handler); err != nil {
			handler.ready.Store(false)
			log.Printf("consumer_error error=%q", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}
}
