// Package hypervisor exposes in-process execution of caller-constructed machines.
// Inputs are architectural state and memory, with no image or host-path policy.
package hypervisor

import (
	"context"
	"io"
	"sync"
)

// ARM64Factory creates an in-process ARM64 execution backend.
type ARM64Factory func(context.Context, ARM64Configuration) (ARM64, error)

var (
	arm64FactoryMu sync.RWMutex
	arm64Factory   ARM64Factory
)

// RegisterARM64Factory registers a fallback ARM64 backend used when native HVF
// is unavailable (e.g. an in-process r2 ARM64 full-system emulator on Linux/amd64).
func RegisterARM64Factory(factory ARM64Factory) {
	arm64FactoryMu.Lock()
	arm64Factory = factory
	arm64FactoryMu.Unlock()
}

func registeredARM64Factory() ARM64Factory {
	arm64FactoryMu.RLock()
	f := arm64Factory
	arm64FactoryMu.RUnlock()
	return f
}

// ARM64Available reports whether NewARM64WithConfiguration can create a VM on this host.
func ARM64Available() bool {
	return arm64NativeAvailable() || registeredARM64Factory() != nil
}

type BlockDevice interface {
	io.ReaderAt
	io.WriterAt
	Size() int64
}
type MMIODevice interface {
	Contains(address uint64, size int) bool
	Read(address uint64, size int) (uint64, error)
	Write(address uint64, size int, value uint64) error
}

// NVMePCIConfiguration describes an ECAM bus and one NVMe function. Interrupt is
// a GIC interrupt ID, including the 32 interrupt offset for SPIs.
type NVMePCIConfiguration struct {
	ConfigBase, ConfigSize, WindowBase, WindowSize, BAR uint64
	Device                                              uint8
	Interrupt                                           uint32
}

type ARM64State struct {
	X                      [31]uint64
	Q                      [32][16]byte
	PC, PState, FPCR, FPSR uint64
	// System uses architectural op0:op1:CRn:CRm:op2 register encodings.
	System map[uint16]uint64
}

// ARM64Configuration locates the architectural interrupt controller. Both zero
// selects the existing default map; platform-specific callers supply both.
type ARM64Configuration struct {
	GICDistributor, GICRedistributor uint64
	// NestedVirtualization exposes a guest EL2 when supported by the host.
	NestedVirtualization bool
	// PrivateAppleISA selects HVF's private ISA level 3, independently of EL2.
	// The executable must have the restricted com.apple.private.hypervisor entitlement.
	PrivateAppleISA bool
}

type Exit struct {
	Reason                                        uint32
	PC, Syndrome, VirtualAddress, PhysicalAddress uint64
}

const (
	ExitCanceled uint32 = iota
	ExitException
	ExitVirtualTimer
	ExitUnknown
	// Terminal platform requests, synthesized by an execution adapter.
	ExitShutdown
	ExitReset
)

const (
	RegisterPC     uint32 = 31
	RegisterFPCR   uint32 = 32
	RegisterFPSR   uint32 = 33
	RegisterPState uint32 = 34
)

// ARM64 owns its mapped RAM and VCPU. Methods other than Cancel must be serialized.
type ARM64 interface {
	MapRAM(base, size uint64) ([]byte, error)
	// ProtectRAM changes stage-2 permissions on a mapped, 16 KiB aligned range.
	ProtectRAM(base, size uint64, read, write, execute bool) error
	Restore(ARM64State) error
	Run(context.Context) (Exit, error)
	Register(index uint32) (uint64, error)
	SetRegister(index uint32, value uint64) error
	SystemRegister(encoding uint16) (uint64, error)
	// Counter reads the native virtual counter and its frequency in Hz.
	Counter() (ticks, frequency uint64, err error)
	// SetSPI drives an architectural GIC shared peripheral interrupt ID.
	SetSPI(id uint32, level bool) error
	HandleSystemInstruction(syndrome uint64) (bool, error)
	HandlePSCI() (bool, error)
	SetDebugExceptionTrapping(bool) error
	DeliverDebugException(Exit) error
	NewNVMePCI(NVMePCIConfiguration, BlockDevice) (MMIODevice, error)
	EmulateMMIO(Exit, MMIODevice) (bool, error)
	// EmulateMMIOInstruction handles a scalar ISV=0 abort from fetched guest code.
	EmulateMMIOInstruction(Exit, uint32, MMIODevice) (bool, error)
	InterruptState() (map[string]uint64, error)
	Advance() error
	Cancel() error
	Close() error
}
