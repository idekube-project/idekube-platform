// Package bus wraps the Valkey client and a small pub/sub bus used to nudge
// other replicas.
//
// Messages are hints, never the source of truth: every subscriber also
// converges by polling the database, so a lost message only costs latency.
package bus

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/valkey-io/valkey-go"

	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/safe"
)

type Handler func(context.Context) error

type Bus struct {
	Client    valkey.Client
	namespace string
	handlers  map[string][]Handler
	// Topics PublishAfter hands to the publisher, so that nothing waits for
	// Valkey to hear a hint.
	outbox chan string
	done   chan struct{}
	log    *slog.Logger
}

// Open connects to Valkey. Every key and channel of the bus is under
// namespace, so that platforms sharing a Valkey, e.g. tests, share nothing.
func Open(url, namespace string) (*Bus, error) {
	options, err := valkey.ParseURL(url)
	if err != nil {
		return nil, err
	}
	client, err := valkey.NewClient(options)
	if err != nil {
		return nil, err
	}
	b := &Bus{
		Client: client, namespace: namespace, handlers: map[string][]Handler{},
		outbox: make(chan string, 256), done: make(chan struct{}), log: logging.For("bus"),
	}
	go b.publish()
	return b, nil
}

// publish sends what PublishAfter queued, each with a short deadline: a
// Valkey that does not answer costs the hints, not the requests.
func (b *Bus) publish() {
	defer close(b.done)
	for topic := range b.outbox {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if err := b.Publish(ctx, topic); err != nil {
			b.log.Warn("publish failed", "topic", topic, "error", err)
		}
		cancel()
	}
}

// Key names a Valkey key under the bus's namespace, e.g. Key("refresh", digest).
func (b *Bus) Key(parts ...string) string {
	return b.namespace + ":" + strings.Join(parts, ":")
}

func (b *Bus) Close() {
	close(b.outbox)
	<-b.done
	b.Client.Close()
}

// Subscribe registers handler for topic; call it before Listen.
func (b *Bus) Subscribe(topic string, handler Handler) {
	b.handlers[topic] = append(b.handlers[topic], handler)
}

func (b *Bus) Publish(ctx context.Context, topic string) error {
	return b.Client.Do(ctx, b.Client.B().Publish().Channel(b.Key("bus", topic)).Message("").Build()).Error()
}

// PublishAfter publishes once a transaction commits, without waiting for
// Valkey; a hint that is lost, or dropped while many are queued, only costs
// latency.
func (b *Bus) PublishAfter(topic string) func(context.Context) {
	return func(context.Context) {
		select {
		case b.outbox <- topic:
		default:
			b.log.Warn("too many hints queued; one is dropped", "topic", topic)
		}
	}
}

func (b *Bus) dispatch(ctx context.Context, topic string) {
	for _, handler := range b.handlers[topic] {
		if err := safe.Do("bus", func() error { return handler(ctx) }); err != nil {
			b.log.Error("handler failed", "topic", topic, "error", err)
		}
	}
}

// Listen delivers published topics to local handlers until ctx ends.
func (b *Bus) Listen(ctx context.Context) {
	channels := map[string]string{}
	for topic := range b.handlers {
		channels[b.Key("bus", topic)] = topic
	}
	if len(channels) == 0 {
		return
	}
	// Handlers run off the connection's goroutine, one signal per topic:
	// messages are hints, so a burst collapses into one run.
	signals := map[string]chan struct{}{}
	names := make([]string, 0, len(channels))
	for channel, topic := range channels {
		names = append(names, channel)
		signal := make(chan struct{}, 1)
		signals[channel] = signal
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case <-signal:
					b.dispatch(ctx, topic)
				}
			}
		}()
	}
	notify := func(channel string) {
		select {
		case signals[channel] <- struct{}{}:
		default:
		}
	}
	// A reconnect may have skipped messages: replay each topic once its
	// subscription is confirmed.
	hooked := valkey.WithOnSubscriptionHook(ctx, func(s valkey.PubSubSubscription) {
		if s.Kind == "subscribe" {
			notify(s.Channel)
		}
	})
	for ctx.Err() == nil {
		err := b.Client.Receive(hooked, b.Client.B().Subscribe().Channel(names...).Build(),
			func(message valkey.PubSubMessage) { notify(message.Channel) })
		if ctx.Err() == nil {
			b.log.Warn("disconnected", "error", err)
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
	}
}
