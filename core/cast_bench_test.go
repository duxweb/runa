package core

import "testing"

func BenchmarkCastPrimitives(b *testing.B) {
	b.Run("IntFromString", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, _ = CastOK[int]("12345")
		}
	})
	b.Run("Int64FromString", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, _ = CastOK[int64]("9876543210")
		}
	})
	b.Run("Float64FromString", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, _ = CastOK[float64]("3.14159")
		}
	})
	b.Run("BoolFromString", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, _ = CastOK[bool]("true")
		}
	})
}
