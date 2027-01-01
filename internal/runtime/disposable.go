package runtime

import (
	"context"

	"github.com/cheetahbyte/project-callosum/internal/computer"
)

func (rt *Runtime) ProvisionDisposable(ctx context.Context) (computer.DisposableInfo, error) {
	if rt.opt.Disposable == nil {
		return computer.DisposableInfo{}, computer.ErrDisposableUnavailable
	}
	return rt.opt.Disposable.Provision(ctx)
}

func (rt *Runtime) InspectDisposable(ctx context.Context, id string) (computer.DisposableInfo, error) {
	if rt.opt.Disposable == nil {
		return computer.DisposableInfo{}, computer.ErrDisposableUnavailable
	}
	return rt.opt.Disposable.Inspect(ctx, id)
}

func (rt *Runtime) RetireDisposable(ctx context.Context, id string) error {
	if rt.opt.Disposable == nil {
		return computer.ErrDisposableUnavailable
	}
	return rt.opt.Disposable.Retire(ctx, id)
}
