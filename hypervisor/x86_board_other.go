//go:build !linux || !amd64

package hypervisor

import (
	"context"
	"fmt"
)

func NewX86Board(context.Context) (X86Board, error) {
	return nil, fmt.Errorf("external x86 interrupt controllers require Linux/amd64 KVM")
}
