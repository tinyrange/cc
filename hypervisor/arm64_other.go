//go:build !darwin || !arm64

package hypervisor

import (
	"context"
	"fmt"
)

func arm64NativeAvailable() bool { return false }

func NewARM64(ctx context.Context) (ARM64, error) {
	return NewARM64WithConfiguration(ctx, ARM64Configuration{})
}
func NewARM64WithConfiguration(ctx context.Context, cfg ARM64Configuration) (ARM64, error) {
	if factory := registeredARM64Factory(); factory != nil {
		return factory(ctx, cfg)
	}
	return nil, fmt.Errorf("ARM64 native continuation requires darwin/arm64")
}
