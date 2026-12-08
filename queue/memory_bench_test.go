package queue

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func BenchmarkMemoryDriverReserve1000(b *testing.B) {
	ctx := context.Background()
	driver := MemoryDriver()
	now := time.Now()
	for i := 0; i < 1000; i++ {
		_, _ = driver.Push(ctx, "default", &JobMessage{
			ID:    fmt.Sprintf("delayed-%d", i),
			Name:  "work",
			RunAt: now.Add(time.Hour),
		})
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		id, err := driver.Push(ctx, "default", &JobMessage{
			ID:    fmt.Sprintf("ready-%d", i),
			Name:  "work",
			RunAt: now.Add(-time.Second),
		})
		if err != nil {
			b.Fatal(err)
		}
		items, err := driver.Reserve(ctx, "default", 1, time.Minute)
		if err != nil || len(items) != 1 {
			b.Fatalf("reserve failed: %v %d", err, len(items))
		}
		if err := driver.Ack(ctx, "default", id); err != nil {
			b.Fatal(err)
		}
	}
}
