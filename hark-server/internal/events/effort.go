package events

import "fmt"

var effortLevels = []string{"default", "low", "medium", "high", "xhigh", "max"}

type Effort struct {
	value string
}

func ParseEffort(raw string) (Effort, error) {
	for _, level := range effortLevels {
		if raw == level {
			return Effort{raw}, nil
		}
	}
	return Effort{}, fmt.Errorf("invalid effort %q: want one of %s", raw, EffortLevels())
}

// EffortLevels lists the accepted levels for help and errors.
func EffortLevels() string {
	list := ""
	for i, level := range effortLevels {
		if i > 0 {
			list += ", "
		}
		list += level
	}
	return list
}

func DefaultEffort() Effort {
	return Effort{"default"}
}

func (e Effort) String() string {
	return e.value
}

// IsDefault reports whether the model's own effort applies, so claude gets no --effort.
func (e Effort) IsDefault() bool {
	return e.value == "default"
}

func (e Effort) MarshalText() ([]byte, error) {
	return []byte(e.value), nil
}

func (e *Effort) UnmarshalText(raw []byte) (err error) {
	*e, err = ParseEffort(string(raw))
	return err
}
