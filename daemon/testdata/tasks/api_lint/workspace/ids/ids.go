// Package ids reads the record ids in Orbit's URLs.
package ids

import (
	"errors"
	"strconv"
)

// Parse reads a record id: a positive decimal integer.
func Parse(s string) (int64, error) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, errors.New("not a record id")
	}
	return n, nil
}
