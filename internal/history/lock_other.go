//go:build !(darwin || linux)

package history

import (
	"context"
	"errors"
	"fmt"
	"os"
)

var errPlatform = errors.New("durable history requires macOS or Linux file locks")

// Fail closed where turn exclusion cannot be enforced.
func lockTry(*os.Root, string) (*os.File, error) {
	return nil, fmt.Errorf("history: %v: %w", errPlatform, ErrStorage)
}

func lockWait(context.Context, *os.Root, string) (*os.File, error) {
	return nil, fmt.Errorf("history: %v: %w", errPlatform, ErrStorage)
}
