//go:build !darwin && !linux

package dirwatch

import "context"

func Watch(context.Context, ...string) (<-chan struct{}, bool) {
	return nil, false
}
