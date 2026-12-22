package events

import (
	"fmt"
	"path/filepath"
	"strings"
)

type Dir struct {
	value string
}

func ParseDir(raw string) (Dir, error) {
	if strings.ContainsRune(raw, 0) {
		return Dir{}, fmt.Errorf("directory %q contains a NUL byte", raw)
	}
	if !filepath.IsAbs(raw) || filepath.Clean(raw) != raw {
		return Dir{}, fmt.Errorf("directory %q is not a clean absolute path", raw)
	}
	return Dir{raw}, nil
}

func (d Dir) String() string {
	return d.value
}

func (d Dir) MarshalText() ([]byte, error) {
	return []byte(d.value), nil
}

func (d *Dir) UnmarshalText(raw []byte) (err error) {
	*d, err = ParseDir(string(raw))
	return err
}
