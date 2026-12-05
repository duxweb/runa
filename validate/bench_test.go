package validate

import "testing"

type benchUser struct {
	Code    string
	Email   string
	Profile struct {
		Handle string
	}
}

func BenchmarkValidateRegex(b *testing.B) {
	user := benchUser{
		Code:  "RUNA-2026-0042",
		Email: "dev@example.com",
	}
	user.Profile.Handle = "runa_core_01"

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		v := New(&user, nil)
		v.Field("Code").Required("required").Regex(`^[A-Z]{4}-[0-9]{4}-[0-9]{4}$`, "invalid code")
		v.Field("Profile.Handle").Required("required").Regex(`^[a-z0-9_]{3,32}$`, "invalid handle")
		if err := v.Run(); err != nil {
			b.Fatal(err)
		}
	}
}
