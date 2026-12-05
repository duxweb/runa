package event

import (
	"context"
	"testing"
)

type benchPayload struct {
	ID   int
	Name string
}

func BenchmarkEventEmit(b *testing.B) {
	registry := New()
	for i := 0; i < 5; i++ {
		priority := i * 10
		registry.On("order.created", func(ctx context.Context, evt *EventOf[benchPayload]) error {
			return nil
		}, Priority(priority))
	}
	ctx := context.Background()
	payload := benchPayload{ID: 42, Name: "widget"}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := registry.Emit(ctx, "order.created", payload); err != nil {
			b.Fatal(err)
		}
	}
}
