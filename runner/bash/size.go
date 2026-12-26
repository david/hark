package bash

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
)

// DefaultMaxOutput is small, as large results fill contexts and cost money. Errors show at the end, so a cut keeps both
// ends.
const DefaultMaxOutput = 30 << 10

var sizePattern = regexp.MustCompile(`^([0-9]+)(B|KiB|MiB|GiB)?$`)

var units = []struct {
	name string
	size int64
}{{"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10}, {"B", 1}}

func ParseSize(raw string) (int64, error) {
	match := sizePattern.FindStringSubmatch(raw)
	if match == nil {
		return 0, fmt.Errorf("invalid size %q: want a number of bytes, optionally followed by B, KiB, MiB or GiB", raw)
	}
	n, err := strconv.ParseInt(match[1], 10, 64)
	unit := int64(1)
	for _, u := range units {
		if u.name == match[2] {
			unit = u.size
		}
	}
	if err != nil || n > math.MaxInt64/unit {
		return 0, fmt.Errorf("size %q is too large", raw)
	}
	if n == 0 {
		return 0, fmt.Errorf("size %q is not positive", raw)
	}
	return n * unit, nil
}

func FormatSize(n int64) string {
	for _, u := range units[:3] {
		if n >= u.size {
			value := math.Round(float64(n)/float64(u.size)*10) / 10
			return strconv.FormatFloat(value, 'f', -1, 64) + " " + u.name
		}
	}
	return strconv.FormatInt(n, 10) + " B"
}
