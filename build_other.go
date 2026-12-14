//go:build !linux

package main

import (
	"context"
	"errors"
	"io"
)

// buildNative rejects package execution on non-Linux hosts.
func buildNative(_ context.Context, _, _ io.Writer, _ packageSelection, _, _, _ string) error {
	return errors.New("build requires a native Linux host")
}
