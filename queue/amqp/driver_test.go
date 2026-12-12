package amqp

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/duxweb/runa/queue"
	amqp091 "github.com/rabbitmq/amqp091-go"
)

func TestAMQPDriverContract(t *testing.T) {
	driver := Driver(nil)
	if driver.Name() != "amqp" {
		t.Fatalf("name = %q", driver.Name())
	}
	if _, ok := driver.(queue.Driver); !ok {
		t.Fatalf("driver does not implement queue.Driver")
	}
}

func TestAMQPOptionsDefaults(t *testing.T) {
	instance := Driver(nil, Prefix("runa"), Exchange("events"), Prefetch(0)).(*driver)
	if instance.options.prefix != "runa" || instance.options.exchange != "events" {
		t.Fatalf("options = %+v", instance.options)
	}
	if instance.options.prefetch != 1 {
		t.Fatalf("prefetch = %d", instance.options.prefetch)
	}

	instance = Driver(nil, Prefetch(8)).(*driver)
	if instance.options.prefetch != 8 {
		t.Fatalf("prefetch = %d", instance.options.prefetch)
	}
}

func TestAMQPClaimsDistinguishDeliveriesWithSameID(t *testing.T) {
	d := Driver(nil).(*driver)
	for _, key := range []string{"old", "current"} {
		d.reserved[key] = reserved{queue: "jobs", message: &queue.JobMessage{ID: "job", ReservationToken: key, Attempt: 1}}
	}
	if _, ok := d.takeReserved(t.Context(), "jobs", "job"); ok {
		t.Fatal("ambiguous delivery consumed")
	}
	old := d.reserved["old"].message.ReservationContext(t.Context())
	if item, ok := d.takeReserved(old, "jobs", "job"); !ok || item.message.ReservationToken != "old" {
		t.Fatal("incorrect delivery consumed")
	}
	if _, ok := d.takeReserved(old, "jobs", "job"); ok {
		t.Fatal("stale delivery consumed")
	}
}

type recordingAcknowledger struct{ acked, requeued bool }

func (r *recordingAcknowledger) Ack(uint64, bool) error { r.acked = true; return nil }
func (r *recordingAcknowledger) Nack(_ uint64, _ bool, requeue bool) error {
	r.requeued = requeue
	return nil
}
func (r *recordingAcknowledger) Reject(_ uint64, requeue bool) error {
	r.requeued = requeue
	return nil
}

func TestReleaseRequeuesOnPublishFailure(t *testing.T) {
	d := Driver(nil).(*driver)
	rec := &recordingAcknowledger{}
	msg := &queue.JobMessage{ID: "j", ReservationToken: "owner"}
	d.reserved["owner"] = reserved{queue: "q", message: msg, delivery: amqp091.Delivery{Acknowledger: rec}}
	if err := d.Release(msg.ReservationContext(t.Context()), "q", "j", 0, "retry"); err == nil || rec.acked || !rec.requeued {
		t.Fatalf("delivery=%+v err=%v", rec, err)
	}
}

func TestQuorumAndFailoverOptions(t *testing.T) {
	opts := defaultOptions()
	if opts.queueArgs() != nil || opts.failover != nil {
		t.Fatal("queue defaults changed")
	}
	enabled := true
	config := amqpConfig{Quorum: &enabled, Failover: []string{"amqps://node2/jobs"}}
	applyAMQPConfig(&opts, config)
	config.Failover[0] = "changed"
	if opts.queueArgs()["x-queue-type"] != "quorum" {
		t.Fatal("quorum configuration ignored")
	}
	if opts.failover == nil || !slices.Equal(opts.failover.urls, []string{"amqps://node2/jobs"}) {
		t.Fatal("endpoint configuration was ignored or aliased caller memory")
	}
	endpoints := []string{"amqps://node3/jobs"}
	applyOptions(&opts, Quorum(), Failover(endpoints...))
	endpoints[0] = "changed"
	if opts.failover == nil || !slices.Equal(opts.failover.urls, []string{"amqps://node3/jobs"}) {
		t.Fatal("endpoint option aliased caller memory")
	}
	applyOptions(&opts, Failover())
	want := defaultOptions()
	applyOptions(&want, Quorum())
	if opts != want {
		t.Fatal("empty failover option did not restore primary-only dialing")
	}
}

func TestFailoverRejectsInvalidTargetsBeforeDialing(t *testing.T) {
	for _, endpoint := range []string{"amqps://node2/other", "amqp://node2/jobs", "", "invalid://user:private@node2/jobs"} {
		opts := defaultOptions()
		applyOptions(&opts, URL("amqps://node1/jobs"), Failover(endpoint))
		if _, err := opts.dial(); err == nil || !strings.Contains(err.Error(), "endpoint 2") || strings.Contains(err.Error(), "private") {
			t.Fatalf("unexpected endpoint validation result: %v", err)
		}
	}
}

func TestInjectedConnectionNeverRedials(t *testing.T) {
	b, d := openBroker(t)
	closed := d.conn.NotifyClose(make(chan *amqp091.Error, 1))
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("peer disconnect not detected")
	}
	d.options.url = "invalid://"
	if _, err := d.connection(); !errors.Is(err, amqp091.ErrClosed) {
		t.Fatalf("unexpected reconnect result: %v", err)
	}
}

func TestCanceledReserveDoesNotConnect(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	d := Driver(nil)
	items, err := d.Reserve(ctx, "jobs", 1, time.Second)
	if !errors.Is(err, context.Canceled) || len(items) != 0 {
		t.Fatalf("reserve returned %d items and %v", len(items), err)
	}
}
