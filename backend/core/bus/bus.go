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
	"sync"
	"time"

	"github.com/valkey-io/valkey-go"

	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/safe"
)

const maxPendingTopics = 1024

type Handler func(context.Context) error

type Bus struct {
	Client    valkey.Client
	namespace string
	handlers  map[string][]Handler

	// Pending topics coalesced by name so a burst of hints on one topic
	// (e.g. reconcile or jobs) never crowds out other topics such as settings
	// or user.authz.
	outMu   sync.Mutex
	pending map[string]struct{}
	order   []string
	closed  bool
	wake    chan struct{}
	done    chan struct{}
	publish func(context.Context, string) error
	log     *slog.Logger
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
	b := newBus(client, namespace)
	go b.runPublisher()
	return b, nil
}

func newBus(client valkey.Client, namespace string) *Bus {
	b := &Bus{
		Client: client, namespace: namespace, handlers: map[string][]Handler{},
		pending: map[string]struct{}{}, wake: make(chan struct{}, 1), done: make(chan struct{}),
		log: logging.For("bus"),
	}
	b.publish = b.Publish
	return b
}

func (b *Bus) enqueue(topic string) {
	b.outMu.Lock()
	if b.closed {
		b.outMu.Unlock()
		return
	}
	if _, dup := b.pending[topic]; dup {
		b.outMu.Unlock()
		return
	}
	if len(b.pending) >= maxPendingTopics {
		b.outMu.Unlock()
		publishTotal.WithLabelValues("dropped").Inc()
		b.log.Warn("too many distinct hints queued; one is dropped", "topic", topic)
		return
	}
	b.pending[topic] = struct{}{}
	b.order = append(b.order, topic)
	publishPending.Set(float64(len(b.pending)))
	b.outMu.Unlock()
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

func (b *Bus) nextTopic() (string, bool) {
	b.outMu.Lock()
	defer b.outMu.Unlock()
	if len(b.order) == 0 {
		return "", false
	}
	topic := b.order[0]
	b.order[0] = ""
	b.order = b.order[1:]
	if len(b.order) == 0 {
		b.order = nil
	}
	delete(b.pending, topic)
	publishPending.Set(float64(len(b.pending)))
	return topic, true
}

// runPublisher sends what PublishAfter queued, each with a short deadline: a
// Valkey that does not answer costs the hints, not the requests.
func (b *Bus) runPublisher() {
	defer close(b.done)
	for {
		for {
			topic, ok := b.nextTopic()
			if !ok {
				break
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			started := time.Now()
			err := b.publish(ctx, topic)
			commandDuration.WithLabelValues("publish").Observe(time.Since(started).Seconds())
			if err != nil {
				publishTotal.WithLabelValues("error").Inc()
				b.log.Warn("publish failed", "topic", topic, "error", err)
			} else {
				publishTotal.WithLabelValues("ok").Inc()
			}
			cancel()
		}
		b.outMu.Lock()
		if len(b.order) > 0 {
			b.outMu.Unlock()
			continue
		}
		if b.closed {
			b.outMu.Unlock()
			return
		}
		b.outMu.Unlock()
		<-b.wake
	}
}

// Key names a Valkey key under the bus's namespace, e.g. Key("refresh", digest).
func (b *Bus) Key(parts ...string) string {
	return b.namespace + ":" + strings.Join(parts, ":")
}

var deleteIfEqual = valkey.NewLuaScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then
  return redis.call('DEL', KEYS[1])
end
return 0`)

// DeleteIfEqual clears only the value the caller consumed.
func (b *Bus) DeleteIfEqual(ctx context.Context, key, value string) error {
	return deleteIfEqual.Exec(ctx, b.Client, []string{key}, []string{value}).Error()
}

func (b *Bus) Close() {
	b.outMu.Lock()
	already := b.closed
	b.closed = true
	b.outMu.Unlock()
	if already {
		return
	}
	select {
	case b.wake <- struct{}{}:
	default:
	}
	<-b.done
	if b.Client != nil {
		b.Client.Close()
	}
}

// Subscribe registers handler for topic; call it before Listen.
func (b *Bus) Subscribe(topic string, handler Handler) {
	b.handlers[topic] = append(b.handlers[topic], handler)
}

// Ping checks Valkey reachability for dependency health checks.
func (b *Bus) Ping(ctx context.Context) error {
	if b == nil || b.Client == nil {
		return ErrUnavailable
	}
	return b.Client.Do(ctx, b.Client.B().Ping().Build()).Error()
}

func (b *Bus) Publish(ctx context.Context, topic string) error {
	if b == nil || b.Client == nil {
		return ErrUnavailable
	}
	return b.Client.Do(ctx, b.Client.B().Publish().Channel(b.Key("bus", topic)).Message("").Build()).Error()
}

// PublishAfter publishes once a transaction commits, without waiting for
// Valkey; duplicate pending topics coalesce so a burst on one topic never
// drops another.
func (b *Bus) PublishAfter(topic string) func(context.Context) {
	return func(context.Context) {
		if b == nil {
			return
		}
		b.enqueue(topic)
	}
}

func (b *Bus) dispatch(ctx context.Context, topic string) {
	for _, handler := range b.handlers[topic] {
		if err := safe.Do("bus", func() error { return handler(ctx) }); err != nil {
			receiveTotal.WithLabelValues("error").Inc()
			b.log.Error("handler failed", "topic", topic, "error", err)
		} else {
			receiveTotal.WithLabelValues("ok").Inc()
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
			reconnectsTotal.Inc()
			b.log.Warn("disconnected", "error", err)
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
	}
}
