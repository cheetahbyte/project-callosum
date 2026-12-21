package runtime

import (
	"context"

	"github.com/cheetahbyte/project-callosum/internal/computer"
)

// ProvisionDisposable creates an isolated container and runs its fixed synthetic task.
// It may return a verified ID alongside an error so callers can inspect the
// same container. It does not roll back or retry failed or uncertain effects.
func (rt *Runtime) ProvisionDisposable(ctx context.Context) (computer.DisposableInfo, error) {
	if rt.opt.Disposable == nil {
		return computer.DisposableInfo{}, computer.ErrDisposableUnavailable
	}
	return rt.opt.Disposable.Provision(ctx)
}

// InspectDisposable reconnects to an existing container by its full immutable ID.
func (rt *Runtime) InspectDisposable(ctx context.Context, id string) (computer.DisposableInfo, error) {
	if rt.opt.Disposable == nil {
		return computer.DisposableInfo{}, computer.ErrDisposableUnavailable
	}
	return rt.opt.Disposable.Inspect(ctx, id)
}

// RetireDisposable removes only the verified container, without forcing a stop.
func (rt *Runtime) RetireDisposable(ctx context.Context, id string) error {
	if rt.opt.Disposable == nil {
		return computer.ErrDisposableUnavailable
	}
	return rt.opt.Disposable.Retire(ctx, id)
}
