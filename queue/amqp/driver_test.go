package amqp

import (
	"testing"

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
