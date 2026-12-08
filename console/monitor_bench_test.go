package console

import (
	"testing"
	"time"
)

func BenchmarkMonitorRecordAccessFullRing(b *testing.B) {
	store := NewMemoryMonitorStore(2000)
	sample := AccessLog{
		Time:    time.Now(),
		Method:  "GET",
		Path:    "/api/users",
		Route:   "/api/users",
		Status:  200,
		Latency: 2 * time.Millisecond,
	}
	for i := 0; i < 2000; i++ {
		store.RecordAccess(sample)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		store.RecordAccess(sample)
	}
}
