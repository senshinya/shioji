package app

import (
	"context"
	"errors"
)

// Android controls an existing device. It has no local execution service.
func EnsureWorker(context.Context, string, string) error {
	return errors.New("Android 不支持本机执行服务")
}
