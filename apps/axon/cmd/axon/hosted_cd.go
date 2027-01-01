package main

import "context"

func (a *attachUI) hostedCDEnabled() bool {
	return a.localHost && a.localSettings.ChangeDirectory && offers[directoryControls](a.client)
}

func (a *attachUI) hostedCD(args string) {
	if !a.hostedCDEnabled() {
		return
	}
	dirs, ok := capability[directoryControls](a, "/cd")
	if !ok {
		return
	}
	a.doRPC(func(ctx context.Context) (func(), error) {
		return nil, dirs.Chdir(ctx, args)
	})
}
