package crud

import (
	"fmt"
	"testing"
)

type benchExportRow struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	Role      string `json:"role"`
	Status    string `json:"status"`
	Region    string `json:"region"`
	Score     int    `json:"score"`
	CreatedAt string `json:"created_at"`
}

func BenchmarkExportTable(b *testing.B) {
	models := make([]*benchExportRow, 500)
	for i := range models {
		models[i] = &benchExportRow{
			ID:        i + 1,
			Name:      fmt.Sprintf("User %d", i+1),
			Email:     fmt.Sprintf("user%d@example.com", i+1),
			Role:      "admin",
			Status:    "active",
			Region:    "us-west",
			Score:     i * 10,
			CreatedAt: "2026-12-05T00:00:00Z",
		}
	}
	exporter := &Exporter[benchExportRow, benchExportRow]{
		config: exportConfig[benchExportRow, benchExportRow]{
			fn: func(c *Context[benchExportRow], item *benchExportRow) (benchExportRow, error) {
				return *item, nil
			},
		},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tbl, err := exporter.table(nil, models)
		if err != nil {
			b.Fatal(err)
		}
		if len(tbl.Rows) != len(models) {
			b.Fatalf("unexpected row count: %d", len(tbl.Rows))
		}
	}
}
