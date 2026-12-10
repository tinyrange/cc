//go:build !darwin && !(linux && (amd64 || arm64))

package virgl

import (
	"errors"

	"j5.nz/cc/internal/virtio"
)

func NewHostRenderer() (virtio.GPURenderer, error) {
	return nil, errors.New("first-party VirGL host rendering is unavailable on this host")
}

func NewHostRendererWithShareGroup(uintptr, uintptr) (virtio.GPURenderer, error) {
	return NewHostRenderer()
}
