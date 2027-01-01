package main

import "context"

func (a *attachUI) hostedCD(args string) {
	dirs, ok := capability[directoryControls](a, "/cd")
	if !ok {
		return
	}
	a.doRPC(func(ctx context.Context) (func(), error) {
		return nil, dirs.Chdir(ctx, args)
	})
}
