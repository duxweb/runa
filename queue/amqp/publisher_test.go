package amqp

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/duxweb/runa/queue"
	amqp091 "github.com/rabbitmq/amqp091-go"
)

// Script the broker side over a private pipe. The driver uses the real AMQP
// client, including its RPC, notification and confirmation dispatch paths.
type broker struct {
	*testing.T
	net.Conn
}

func (b broker) read(n int) []byte {
	b.Helper()
	buf := make([]byte, n)
	if _, err := io.ReadFull(b.Conn, buf); err != nil {
		b.Fatal(err)
	}
	return buf
}

func (b broker) receive(kind byte, method ...byte) []byte {
	b.Helper()
	header := b.read(7)
	size := binary.BigEndian.Uint32(header[3:])
	if header[0] != kind || size > 1<<20 {
		b.Fatalf("unexpected frame header: %x", header)
	}
	payload := b.read(int(size))
	if b.read(1)[0] != 0xce || !bytes.HasPrefix(payload, method) {
		b.Fatalf("expected %x, got %x", method, payload)
	}
	return payload
}

func (b broker) send(kind, channel byte, payload ...byte) {
	b.Helper()
	frame := binary.BigEndian.AppendUint32([]byte{kind, 0, channel}, uint32(len(payload)))
	frame = append(frame, payload...)
	if _, err := b.Write(append(frame, 0xce)); err != nil {
		b.Fatal(err)
	}
}

func openBroker(t *testing.T) (broker, *driver) {
	t.Helper()
	client, peer := net.Pipe()
	t.Cleanup(func() { _ = client.Close(); _ = peer.Close() })
	b := broker{t, peer}
	if err := peer.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	ready := make(chan *amqp091.Connection, 1)
	go func() {
		conn, _ := amqp091.Open(client, amqp091.Config{SASL: []amqp091.Authentication{&amqp091.PlainAuth{}}, Vhost: "/"})
		ready <- conn
	}()
	b.read(8)
	b.send(1, 0, 0, 10, 0, 10, 0, 9, 0, 0, 0, 0, 0, 0, 0, 5, 'P', 'L', 'A', 'I', 'N', 0, 0, 0, 5, 'e', 'n', '_', 'U', 'S')
	b.receive(1, 0, 10, 0, 11)
	b.send(1, 0, 0, 10, 0, 30, 0, 8, 0, 2, 0, 0, 0, 0)
	b.receive(1, 0, 10, 0, 31)
	b.receive(1, 0, 10, 0, 40)
	b.send(1, 0, 0, 10, 0, 41, 0)
	conn := <-ready
	if conn == nil {
		t.Fatal("AMQP handshake failed")
	}
	return b, Driver(conn, ConfirmTimeout(2*time.Second)).(*driver)
}

func (b broker) receivePublish() ([]byte, []byte) {
	b.Helper()
	b.receive(1, 0, 20, 0, 10)
	b.send(1, 1, 0, 20, 0, 11, 0, 0, 0, 0)
	b.receive(1, 0, 85, 0, 10)
	b.send(1, 1, 0, 85, 0, 11)
	b.receive(1, 0, 50, 0, 10)
	b.send(1, 1, 0, 50, 0, 11, 1, 'q', 0, 0, 0, 0, 0, 0, 0, 0)
	publish := b.receive(1, 0, 60, 0, 40)
	if publish[len(publish)-1]&1 == 0 {
		b.Fatal("publish must be mandatory")
	}
	header := b.receive(2)
	body := b.receive(3)
	var msg queue.JobMessage
	if err := json.Unmarshal(body, &msg); err != nil || msg.ID != "j" || msg.Attempt != 1 || msg.LastError != "retry" {
		b.Fatalf("invalid retry: %+v, %v", msg, err)
	}
	return header, body
}

func TestRetryRequiresRoutedPublisherConfirmation(t *testing.T) {
	for _, scenario := range []string{"ack", "nack", "return", "disconnect", "timeout", "cancel"} {
		t.Run(scenario, func(t *testing.T) {
			b, d := openBroker(t)
			rec := &recordingAcknowledger{}
			msg := &queue.JobMessage{ID: "j", ReservationToken: "owner", Attempt: 1}
			d.reserved["owner"] = reserved{queue: "q", message: msg, delivery: amqp091.Delivery{Acknowledger: rec}}
			ctx, cancel := context.WithCancel(msg.ReservationContext(t.Context()))
			defer cancel()
			if scenario == "timeout" {
				d.options.confirmTimeout = 400 * time.Millisecond
			}
			result := make(chan error, 1)
			go func() { result <- d.Release(ctx, "q", "j", time.Second, "retry") }()
			header, body := b.receivePublish()
			select {
			case err := <-result:
				t.Fatalf("completed before confirmation: %v", err)
			default:
			}
			switch scenario {
			case "return":
				b.send(1, 1, 0, 60, 0, 50, 1, 56, 8, 'N', 'O', '_', 'R', 'O', 'U', 'T', 'E', 0, 1, 'q')
				b.send(2, 1, header...)
				b.send(3, 1, body...)
				fallthrough
			case "ack":
				b.send(1, 1, 0, 60, 0, 80, 0, 0, 0, 0, 0, 0, 0, 1, 0)
			case "nack":
				b.send(1, 1, 0, 60, 0, 120, 0, 0, 0, 0, 0, 0, 0, 1, 0)
			case "disconnect":
				_ = b.Close()
			case "cancel":
				cancel()
			}
			err := <-result
			wantAck := scenario == "ack"
			if (err == nil) != wantAck || rec.acked != wantAck || rec.requeued == wantAck {
				t.Fatalf("delivery=%+v err=%v", rec, err)
			}
			if scenario == "timeout" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal(err)
			}
			if scenario == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- d.Close(t.Context()) }()
			if scenario != "disconnect" {
				b.receive(1, 0, 20, 0, 40)
				b.send(1, 1, 0, 20, 0, 41)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if scenario != "disconnect" && d.conn.IsClosed() {
				t.Fatal("driver closed an injected connection")
			}
		})
	}
}
