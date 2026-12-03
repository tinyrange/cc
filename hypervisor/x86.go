package hypervisor

import (
	"context"

	"j5.nz/cc/hypervisor/x86state"
)

// X86Exit exposes architectural exits. IO.Data is borrowed until execution
// resumes (including after a RunUntil handler returns true); fill it for input
// instructions. CompleteMMIORead completes MMIO reads.
type X86Exit = x86state.Exit

// RAMRegion maps a page-aligned range of a shared backing allocation.
// Unmapped ranges remain device apertures and generate MMIO exits.
type RAMRegion = x86state.RAMRegion

const (
	X86ExitIO        uint32 = 2
	X86ExitDebug     uint32 = 4
	X86ExitHLT       uint32 = 5
	X86ExitMMIO      uint32 = 6
	X86ExitIRQWindow uint32 = 7
	X86ExitShutdown  uint32 = 8
)

// X86ReadOnlyFallbackMSRs is an optional machine-owner capability for registers
// unknown to the accelerator. Configure before any CPU runs. Values are copied
// and shared by all CPUs; known registers remain accelerator-owned, and unknown
// writes or unlisted reads still fault. This machine policy is not CPU snapshot
// state and must be configured separately on a newly created restore target.
type X86ReadOnlyFallbackMSRs interface {
	SetReadOnlyFallbackMSRs(map[uint32]uint64) error
}

// X86 is one CPU execution view. NewX86 owns its machine; NewX86WithCPUs
// gives CPU0 ownership and borrowed secondary views. Methods except Cancel and
// SetIRQ must be serialized for each CPU; memory mapping requires all CPUs idle.
// The PC interrupt controllers and interval timer are provided by the backend.
// Firmware, disk and display device semantics belong to the caller.
type X86 interface {
	// SupportedCPUID returns an owned table of accelerator-supported leaves.
	SupportedCPUID() ([]x86state.CPUIDEntry, error)
	// SetCPUID installs the machine's feature policy before the first Run.
	SetCPUID([]x86state.CPUIDEntry) error
	MapRAM(base, size uint64) ([]byte, error)
	MapRAMRegions(size uint64, regions []RAMRegion) ([]byte, error)
	Registers() (x86state.Registers, error)
	SystemRegisters() (x86state.SystemRegisters, error)
	SetRegisters(x86state.Registers) error
	SetSystemRegisters(x86state.SystemRegisters) error
	Run(context.Context) (X86Exit, error)
	// RunUntil services handled exits within one native execution call. The
	// caller supplies a context deadline when an execution bound is required.
	// The handler runs synchronously on the owning CPU thread. Returning false
	// leaves the exit to the caller; an error or context cancellation stops the
	// call. Every guest instruction still executes through the accelerator.
	RunUntil(context.Context, func(X86Exit) (bool, error)) (X86Exit, error)
	// CompleteIO commits a pending IO/MMIO operation without executing the
	// next instruction. Call before inspecting or changing CPU state after IO.
	CompleteIO() error
	CompleteMMIORead(value uint64, size uint32)
	// SetIRQ may run concurrently with Run/RunUntil. The caller must join
	// pending IRQ delivery before Close.
	SetIRQ(line uint32, level bool) error
	// InterruptState inspects VM-wide controllers and per-CPU LAPIC state.
	// Pause and join all CPUs before calling; it is not a RunUntil callback API.
	InterruptState() (map[string]uint64, error)
	Cancel() error
	Close() error
}

// X86Board exposes a single CPU with interrupt vectors supplied by an external device model.
// Calls are serialized with Run. RequestInterruptWindow reports whether injection is ready.
type X86Board interface {
	X86
	RequestInterruptWindow(bool) bool
	InjectVector(vector byte, nmi bool) error
}
