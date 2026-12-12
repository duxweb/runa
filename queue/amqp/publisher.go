package amqp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/queue"
	amqp091 "github.com/rabbitmq/amqp091-go"
)

// One outstanding publish per channel makes a mandatory return unambiguous,
// including when a caller retries with the same message ID.
type publisher struct {
	channel *amqp091.Channel
	returns <-chan amqp091.Return
}

func (driver *driver) Push(ctx context.Context, queueName string, job *queue.JobMessage) (string, error) {
	ctx, cancel := context.WithTimeout(core.NormalizeContext(ctx), driver.options.confirmTimeout)
	defer cancel()
	item, err := job.ForPush(queueName, "amqp", core.Now())
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(item)
	if err != nil {
		return "", err
	}
	msg := amqp091.Publishing{ContentType: "application/json", DeliveryMode: amqp091.Persistent, MessageId: item.ID, Timestamp: core.Now(), Body: body}
	select {
	case <-driver.closing:
		return "", amqp091.ErrClosed
	case <-ctx.Done():
		return "", ctx.Err()
	case driver.publishSlot <- struct{}{}:
	}
	// Channel RPCs and writes cannot be interrupted with a context. Keep
	// ownership until they finish, even if the caller stops waiting. Never
	// queue a second goroutine behind a blocked broker operation.
	result := make(chan error, 1)
	go func() {
		defer func() { <-driver.publishSlot }()
		err := driver.publish(ctx, driver.queueName(queueName), msg)
		result <- err
		if err != nil && driver.publisher != nil {
			_ = driver.publisher.channel.Close()
			driver.publisher = nil
		}
	}()
	select {
	case <-driver.closing:
		return "", amqp091.ErrClosed
	case <-ctx.Done():
		return "", ctx.Err()
	case err := <-result:
		if err != nil {
			return "", err
		}
		return item.ID, nil
	}
}

func (driver *driver) publish(ctx context.Context, name string, msg amqp091.Publishing) error {
	select {
	case <-driver.closing:
		return amqp091.ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	pub := driver.publisher
	if pub == nil || pub.channel.IsClosed() {
		conn, err := driver.connection()
		if err != nil {
			return err
		}
		ch, err := conn.Channel()
		if err != nil {
			return err
		}
		pub = &publisher{channel: ch, returns: ch.NotifyReturn(make(chan amqp091.Return, 1))}
		driver.publisher = pub
		if err := ch.Confirm(false); err != nil {
			return err
		}
	}
	if _, err := pub.channel.QueueDeclare(name, true, false, false, false, driver.options.queueArgs()); err != nil {
		return err
	}
	confirmation, err := pub.channel.PublishWithDeferredConfirmWithContext(ctx, driver.options.exchange, name, true, false, msg)
	if err != nil {
		return err
	}
	if confirmation == nil {
		return errors.New("amqp: publisher confirms unavailable")
	}
	acked, err := confirmation.WaitContext(ctx)
	if err != nil {
		return err
	}
	if !acked {
		return errors.New("amqp: publish negatively acknowledged or channel closed")
	}
	// RabbitMQ sends basic.return before basic.ack on an unroutable
	// mandatory publish. The AMQP reader queues it before signaling the ack.
	select {
	case ret, ok := <-pub.returns:
		if !ok {
			return amqp091.ErrClosed
		}
		return fmt.Errorf("amqp: message returned by broker (%d): %s", ret.ReplyCode, ret.ReplyText)
	default:
		return nil
	}
}
