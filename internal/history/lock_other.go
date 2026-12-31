//go:build !(darwin || linux)

package history

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"
)

var errPlatform = errors.New("durable history requires macOS or Linux file locks")

func lockTry(*os.Root, string) (*os.File, error) {
	return nil, fmt.Errorf("history: %v: %w", errPlatform, ErrStorage)
}

func lockProbe(*os.Root, string) (*os.File, error) {
	return nil, fmt.Errorf("history: %v: %w", errPlatform, ErrStorage)
}

func lockWait(context.Context, *os.Root, string, time.Duration, error) (*os.File, error) {
	return nil, fmt.Errorf("history: %v: %w", errPlatform, ErrStorage)
}

func lockShared(context.Context, *os.Root, string, time.Duration, error) (*os.File, error) {
	return nil, fmt.Errorf("history: %v: %w", errPlatform, ErrStorage)
}

func unlock(*os.File) error { return errPlatform }

var lockBusy func(name string)
