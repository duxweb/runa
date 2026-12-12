package amqp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"sync"
	"time"

	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/queue"
	amqp091 "github.com/rabbitmq/amqp091-go"
)

var ErrUnsupported = queue.ErrUnsupported

// Driver creates an AMQP queue driver.
//
// AMQP is intentionally kept in a subpackage so the core queue package does not
// depend on RabbitMQ-specific APIs.
func Driver(conn *amqp091.Connection, items ...Option) queue.Driver {
	opts := defaultOptions()
	applyOptions(&opts, items...)
	normalizeOptions(&opts)
	return newDriver(conn, opts, false)
}

func newDriver(conn *amqp091.Connection, opts options, ownsConn bool) queue.Driver {
	return &driver{
		conn: conn, options: opts, ownsConn: ownsConn,
		reserved: make(map[string]reserved), consumers: make(map[string]consumer),
		publishSlot: make(chan struct{}, 1), closing: make(chan struct{}), closed: make(chan struct{}),
	}
}

type driver struct {
	connMu          sync.Mutex
	conn            *amqp091.Connection
	options         options
	ownsConn        bool
	consumerMu      sync.Mutex
	reservationMu   sync.Mutex
	reserved        map[string]reserved
	consumers       map[string]consumer
	publishSlot     chan struct{}
	publisher       *publisher
	closing, closed chan struct{}
	closeOnce       sync.Once
	closeErr        error
}

func (driver *driver) Name() string { return driver.options.driverName }

func (driver *driver) Reserve(ctx context.Context, queueName string, limit int, lease time.Duration) ([]*queue.JobMessage, error) {
	ctx = core.NormalizeContext(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 1
	}
	consumer, err := driver.consumer(queueName)
	if err != nil {
		return nil, err
	}
	items := make([]*queue.JobMessage, 0, limit)
	timer := time.NewTimer(50 * time.Millisecond)
	defer timer.Stop()
	for len(items) < limit {
		select {
		case delivery, ok := <-consumer.deliveries:
			if !ok {
				driver.consumerMu.Lock()
				if driver.consumers[queueName].channel == consumer.channel {
					delete(driver.consumers, queueName)
				}
				driver.consumerMu.Unlock()
				_ = consumer.channel.Close()
				driver.discardReservations(consumer.channel)
				return items, amqp091.ErrClosed
			}
			var item queue.JobMessage
			if err := json.Unmarshal(delivery.Body, &item); err != nil {
				if err := delivery.Nack(false, false); err != nil {
					return items, err
				}
				continue
			}
			if item.ID == "" {
				item.ID = delivery.MessageId
			}
			if item.ID == "" {
				item.ID = fmt.Sprintf("amqp-%d", core.Now().UnixNano())
			}
			if item.RunAt.After(core.Now()) {
				// Avoid repeatedly requeueing the same future job in a tight loop.
				if err := delivery.Nack(false, true); err != nil {
					return items, err
				}
				return items, nil
			}
			item.Queue = queueName
			item.Attempt++
			item.ReservationToken = rand.Text()
			if lease > 0 {
				item.ReservedUntil = core.Now().Add(lease)
			}
			driver.reservationMu.Lock()
			if consumer.channel.IsClosed() {
				driver.reservationMu.Unlock()
				return items, amqp091.ErrClosed
			}
			snapshot := item
			driver.reserved[item.ReservationToken] = reserved{queue: queueName, delivery: delivery, message: &snapshot}
			driver.reservationMu.Unlock()
			items = append(items, &item)
		case <-timer.C:
			return items, nil
		case <-ctx.Done():
			if len(items) > 0 {
				return items, nil
			}
			return nil, ctx.Err()
		}
	}
	return items, nil
}

func (driver *driver) Ack(ctx context.Context, queueName string, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	item, ok := driver.takeReserved(ctx, queueName, id)
	if !ok {
		return fmt.Errorf("job %s is not reserved", id)
	}
	return item.delivery.Ack(false)
}

func (driver *driver) Release(ctx context.Context, queueName string, id string, delay time.Duration, reason string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	item, ok := driver.takeReserved(ctx, queueName, id)
	if !ok {
		return fmt.Errorf("job %s is not reserved", id)
	}
	message := item.message
	message.RunAt = core.Now().Add(delay)
	message.LastError = reason
	message.ReservedUntil = time.Time{}
	message.UpdatedAt = core.Now()
	// Keep the original delivery available if the retry cannot be published.
	if _, err := driver.Push(ctx, queueName, message); err != nil {
		return errors.Join(err, item.delivery.Nack(false, true))
	}
	return item.delivery.Ack(false)
}

func (driver *driver) Fail(ctx context.Context, queueName string, id string, reason string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	item, ok := driver.takeReserved(ctx, queueName, id)
	if !ok {
		return fmt.Errorf("job %s is not reserved", id)
	}
	// Let the broker's dead-letter policy handle terminal failures.
	return item.delivery.Nack(false, false)
}

// AMQP holds a delivery until acknowledgment or channel shutdown.
func (driver *driver) RequiresLeaseRenewal() bool { return false }

func (driver *driver) Renew(context.Context, string, string, time.Duration) error {
	return ErrUnsupported
}

func (driver *driver) Delete(context.Context, string, string) error {
	return ErrUnsupported
}

func (driver *driver) Purge(context.Context, string, queue.JobState, time.Time) (int64, error) {
	return 0, ErrUnsupported
}

func (driver *driver) Count(context.Context, string, queue.JobState) (int64, error) {
	return 0, ErrUnsupported
}

func (driver *driver) List(context.Context, string, queue.JobQuery) ([]*queue.JobMessage, error) {
	return nil, ErrUnsupported
}

func (driver *driver) Close(ctx context.Context) error {
	ctx = core.NormalizeContext(ctx)
	driver.closeOnce.Do(func() {
		close(driver.closing)
		go func() {
			defer close(driver.closed)
			driver.closeErr = driver.shutdown()
		}()
	})
	select {
	case <-driver.closed:
		return driver.closeErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (driver *driver) shutdown() error {
	if driver.ownsConn {
		driver.connMu.Lock()
		defer driver.connMu.Unlock()
		if driver.conn == nil || driver.conn.IsClosed() {
			return nil
		}
		return driver.conn.CloseDeadline(time.Now().Add(driver.options.confirmTimeout))
	}
	// Injected connections remain open. Close only this driver's channels.
	driver.consumerMu.Lock()
	consumers := driver.consumers
	driver.consumers = nil
	driver.consumerMu.Unlock()
	var err error
	for _, item := range consumers {
		err = errors.Join(err, item.channel.Close())
	}
	driver.publishSlot <- struct{}{}
	defer func() { <-driver.publishSlot }()
	if driver.publisher != nil {
		err = errors.Join(err, driver.publisher.channel.Close())
	}
	return err
}

// Reconnect on the next operation. Never replay a publish whose outcome is
// ambiguous or reuse a channel with delivery tags from another connection.
func (driver *driver) connection() (*amqp091.Connection, error) {
	driver.connMu.Lock()
	defer driver.connMu.Unlock()
	select {
	case <-driver.closing:
		return nil, amqp091.ErrClosed
	default:
	}
	if driver.conn == nil {
		return nil, errors.New("amqp connection is nil")
	}
	if !driver.conn.IsClosed() {
		return driver.conn, nil
	}
	if !driver.ownsConn {
		return nil, amqp091.ErrClosed
	}
	conn, err := driver.options.dial()
	if err != nil {
		return nil, err
	}
	driver.conn = conn
	return conn, nil
}

func (driver *driver) discardReservations(channel *amqp091.Channel) {
	driver.reservationMu.Lock()
	defer driver.reservationMu.Unlock()
	maps.DeleteFunc(driver.reserved, func(_ string, item reserved) bool {
		return item.delivery.Acknowledger == channel
	})
}

func (driver *driver) consumer(queueName string) (consumer, error) {
	driver.consumerMu.Lock()
	defer driver.consumerMu.Unlock()
	select {
	case <-driver.closing:
		return consumer{}, amqp091.ErrClosed
	default:
	}
	if item, ok := driver.consumers[queueName]; ok {
		if !item.channel.IsClosed() {
			return item, nil
		}
		delete(driver.consumers, queueName)
		driver.discardReservations(item.channel)
	}
	conn, err := driver.connection()
	if err != nil {
		return consumer{}, err
	}
	ch, err := conn.Channel()
	if err != nil {
		return consumer{}, err
	}
	name := driver.queueName(queueName)
	if _, err := ch.QueueDeclare(name, true, false, false, false, driver.options.queueArgs()); err != nil {
		_ = ch.Close()
		return consumer{}, err
	}
	if err := ch.Qos(driver.options.prefetch, 0, false); err != nil {
		_ = ch.Close()
		return consumer{}, err
	}
	deliveries, err := ch.Consume(name, "", false, false, false, false, nil)
	if err != nil {
		_ = ch.Close()
		return consumer{}, err
	}
	item := consumer{channel: ch, deliveries: deliveries}
	driver.consumers[queueName] = item
	return item, nil
}

func (driver *driver) takeReserved(ctx context.Context, queueName, id string) (reserved, bool) {
	driver.reservationMu.Lock()
	defer driver.reservationMu.Unlock()
	token := queue.ReservationToken(ctx)
	if token == "" {
		// A bare ID cannot identify a redelivery or two concurrent deliveries.
		for key, item := range driver.reserved {
			if item.queue == queueName && item.message.ID == id {
				if token != "" || item.delivery.Redelivered || item.message.Attempt != 1 {
					return reserved{}, false
				}
				token = key
			}
		}
	}
	item, ok := driver.reserved[token]
	if !ok || item.queue != queueName || item.message.ID != id {
		return reserved{}, false
	}
	delete(driver.reserved, token)
	if ch, ok := item.delivery.Acknowledger.(*amqp091.Channel); ok && ch.IsClosed() {
		return reserved{}, false
	}
	return item, true
}

func (driver *driver) queueName(name string) string {
	if driver.options.prefix == "" {
		return name
	}
	return driver.options.prefix + "." + name
}

type consumer struct {
	channel    *amqp091.Channel
	deliveries <-chan amqp091.Delivery
}

type reserved struct {
	queue    string
	delivery amqp091.Delivery
	message  *queue.JobMessage
}
