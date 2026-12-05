//go:build darwin

package diagram

import "context"

// RenderEmbedded uses the same Pele build, JavaScriptCore engine, and SVG
// normalization as the Mac helper without spawning child processes.
func RenderEmbedded(ctx context.Context, req Request) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	return evaluateSource(req, func(req Request) (string, error) {
		return evaluatePeleContext(ctx, req)
	})
}
