package route

import (
	"encoding/json"
	"strconv"
	"strings"
)

// FormUint64 accepts a JSON integer or decimal string. Empty form selections
// (null or blank strings) clear the value to zero. Use only on inputs where
// clearing and zero have the same meaning. Omitted fields stay unchanged.
type FormUint64 uint64

func (id *FormUint64) UnmarshalJSON(data []byte) error {
	raw := strings.TrimSpace(string(data))
	if raw == "null" {
		*id = 0
		return nil
	}
	if strings.HasPrefix(raw, "\"") {
		var value string
		if err := json.Unmarshal(data, &value); err != nil {
			return err
		}
		raw = strings.TrimSpace(value)
		if raw == "" {
			*id = 0
			return nil
		}
	}
	value, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return err
	}
	*id = FormUint64(value)
	return nil
}
