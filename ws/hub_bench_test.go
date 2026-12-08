package ws

import (
	"fmt"
	"testing"
)

func BenchmarkHubBroadcastLocal100(b *testing.B) {
	hub := New("bench", Config{SendBuffer: 1024})
	clients := make([]*Client, 100)
	for i := range clients {
		c := newClient(hub, nil, Identity{ID: fmt.Sprintf("c-%d", i)}, "", "")
		clients[i] = c
		hub.clients[c.id] = c
	}
	packet := Packet{Event: "tick", Data: map[string]any{"price": 123.45, "symbol": "RUNA"}}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := hub.broadcastLocal(packet); err != nil {
			b.Fatal(err)
		}
		for _, c := range clients {
			<-c.send
		}
	}
}
