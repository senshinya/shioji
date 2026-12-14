//go:build !android

package supervisor

import "errors"

// Linux has no legacy host without an authenticated launch marker.
func legacyMarker(int) (string, error) { return "", errors.New("Linux 服务缺少实例标识") }
