package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/IBM/sarama"
)

func env(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return fallback
}

func run() error {
	port := env("PORT", "8082")
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("invalid PORT")
	}
	brokers := strings.Split(env("KAFKA_BROKERS", "localhost:9092"), ",")
	for i := range brokers {
		brokers[i] = strings.TrimSpace(brokers[i])
		if _, _, err := net.SplitHostPort(brokers[i]); err != nil {
			return fmt.Errorf("invalid KAFKA_BROKERS: %w", err)
		}
	}
	groupID := env("KAFKA_GROUP_ID", "cinemaabyss-events-mvp")
	if strings.TrimSpace(groupID) == "" {
		return fmt.Errorf("KAFKA_GROUP_ID cannot be empty")
	}
	signals, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	client, err := connectKafka(signals, brokers)
	if err != nil {
		return err
	}
	defer client.Close()
	producer, err := sarama.NewSyncProducerFromClient(client)
	if err != nil {
		return err
	}
	defer producer.Close()
	group, err := sarama.NewConsumerGroupFromClient(groupID, client)
	if err != nil {
		return err
	}
	defer group.Close()
	consumerCtx, cancelConsumer := context.WithCancel(context.Background())
	defer cancelConsumer()
	handler := &consumer{}
	consumerDone := make(chan struct{})
	go func() { defer close(consumerDone); consume(consumerCtx, group, handler) }()
	go func() {
		for err := range group.Errors() {
			log.Printf("consumer_error error=%q", err)
		}
	}()
	a := api{
		publish: func(topic, key string, value []byte) (int32, int64, error) {
			return producer.SendMessage(&sarama.ProducerMessage{Topic: topic, Key: sarama.StringEncoder(key), Value: sarama.ByteEncoder(value)})
		},
		health: func() error {
			if !handler.ready.Load() {
				return fmt.Errorf("consumer is not ready")
			}
			return client.RefreshMetadata(topics...)
		},
	}
	srv := &http.Server{Addr: ":" + port, Handler: a, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
	serverError := make(chan error, 1)
	go func() { serverError <- srv.ListenAndServe() }()
	log.Printf("events port=%s group=%s topics=%v", port, groupID, topics)
	select {
	case <-signals.Done():
	case err = <-serverError:
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if shutdownErr := srv.Shutdown(shutdown); shutdownErr != nil {
		_ = srv.Close()
	}
	cancelConsumer()
	<-consumerDone
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
