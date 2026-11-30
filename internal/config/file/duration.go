package file

import (
	"encoding/json"
	"fmt"
	"time"
)

type Duration time.Duration

func (d *Duration) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return fmt.Errorf("длительность должна быть строкой вида \"1s\", получено %s", data)
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("не удалось разобрать длительность %q: %w", s, err)
	}
	*d = Duration(v)
	return nil
}
