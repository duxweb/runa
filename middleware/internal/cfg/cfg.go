package cfg

// First returns the first config or the zero value when none is provided.
func First[T any](configs ...T) T {
	if len(configs) > 0 {
		return configs[0]
	}
	var zero T
	return zero
}

// Or returns value when non-zero, otherwise fallback.
func Or[T comparable](value, fallback T) T {
	var zero T
	if value == zero {
		return fallback
	}
	return value
}

// OrSlice returns value when non-nil, otherwise fallback.
func OrSlice[T any](value, fallback []T) []T {
	if value == nil {
		return fallback
	}
	return value
}
