package main

import (
	"context"
	"errors"
)

func prepareBridge(context.Context, string) error { return nil }
func serviceRegistration(context.Context, string, string) error {
	return errors.New("macOS 后台项由应用宿主管理")
}
