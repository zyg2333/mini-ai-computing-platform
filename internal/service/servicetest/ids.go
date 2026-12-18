package servicetest

import (
	"errors"
	"fmt"

	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
)

// WithTaskIDs generates deterministic UUIDs with the given numeric suffixes.
// Without an explicit order, suffixes increase from 1.
func WithTaskIDs(order ...int) service.Option {
	next := 0
	return service.WithIDGenerator(func() (string, error) {
		number := next + 1
		if len(order) != 0 {
			if next == len(order) {
				return "", errors.New("no more test IDs")
			}
			number = order[next]
		}
		next++
		return fmt.Sprintf("00000000-0000-4000-8000-%012d", number), nil
	})
}
