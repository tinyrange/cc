//go:build linux && (amd64 || arm64)

package virgl

import (
	"bytes"
	"image"
	"testing"

	"j5.nz/cc/internal/virtio"
)

// Closing one guest must leave the other guest's EGL display usable.
func TestSurfacelessScanoutAcrossGuests(t *testing.T) {
	a, err := newGLHost()
	if err != nil {
		t.Skipf("surfaceless desktop OpenGL unavailable: %v", err)
	}
	b, err := newGLHost()
	if err != nil {
		a.close()
		t.Fatal(err)
	}
	defer b.close()
	if err := a.close(); err != nil {
		t.Fatal(err)
	}
	desc := virtio.GPUResource3D{ID: 1, Target: 2, Format: virglFormatB8G8R8A8UNorm, Width: 1, Height: 1, Depth: 1, ArraySize: 1}
	if err := b.createResource(desc); err != nil {
		t.Fatal(err)
	}
	pixel := []byte{21, 54, 87, 255}
	res := &resource{description: desc, data: pixel}
	if err := b.transferToHost(res, virtio.GPUTransfer3D{ResourceID: 1, Stride: 4, Box: virtio.GPUBox{Width: 1, Height: 1, Depth: 1}}); err != nil {
		t.Fatal(err)
	}
	got, stride, err := b.readScanout(res, image.Rect(0, 0, 1, 1))
	if err != nil || stride != 4 || !bytes.Equal(got, pixel) {
		t.Fatalf("scanout = %v, stride %d, error %v", got, stride, err)
	}
}
