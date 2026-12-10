//go:build linux && amd64

package hypervisor

import (
	"context"
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
	"j5.nz/cc/internal/hv/kvm"
)

type nativeX86 struct {
	vm          *kvm.VM
	threads     []*x86Thread
	borrowed    bool
	slot        uint32
	allocations [][]byte
	a20Disabled bool
	mappings    []RAMRegion
}

func (n *nativeX86) MapRAMRegions(size uint64, regions []RAMRegion) ([]byte, error) {
	if size == 0 || size > uint64(^uint(0)>>1) || size%4096 != 0 || len(regions) == 0 || n.slot != 0 || len(n.allocations) != 0 {
		return nil, fmt.Errorf("invalid RAM layout or RAM already mapped")
	}
	for i, r := range regions {
		if r.Size == 0 || r.Offset > size || r.Size > size-r.Offset || r.Address > ^uint64(0)-r.Size || (r.Address|r.Offset|r.Size)%4096 != 0 {
			return nil, fmt.Errorf("invalid RAM region %d", i)
		}
		for _, prior := range regions[:i] {
			if r.Address < prior.Address+prior.Size && prior.Address < r.Address+r.Size {
				return nil, fmt.Errorf("overlapping RAM regions")
			}
		}
	}
	ram, err := unix.Mmap(-1, 0, int(size), unix.PROT_READ|unix.PROT_WRITE, unix.MAP_ANONYMOUS|unix.MAP_PRIVATE)
	if err != nil {
		return nil, err
	}
	n.allocations = append(n.allocations, ram)
	for _, r := range regions {
		if err = n.vm.MapSharedMemory(ram[r.Offset:r.Offset+r.Size], r.Address); err != nil {
			return nil, err
		}
	}
	n.mappings = append([]RAMRegion(nil), regions...)
	return ram, nil
}

// SetA20 changes native CPU address decoding, not the RAM contents.
// The PC owner must serialize it with Run and reflect the same gate in MMIO.
func (n *nativeX86) SetA20(enabled bool) error {
	if n.a20Disabled == !enabled {
		return nil
	}
	if len(n.allocations) != 1 {
		return fmt.Errorf("A20 requires a shared RAM layout")
	}
	layout := n.mappings
	var err error
	if !enabled {
		layout, err = A20Layout(layout)
		if err != nil {
			return err
		}
	}
	ram := n.allocations[0]
	regions := make([]kvm.SharedMemoryRegion, 0, len(layout))
	for _, r := range layout {
		regions = append(regions, kvm.SharedMemoryRegion{Address: r.Address, Memory: ram[r.Offset : r.Offset+r.Size]})
	}
	if err = n.vm.ReplaceSharedMemory(regions); err != nil {
		return err
	}
	n.a20Disabled = !enabled
	return nil
}

func (n *nativeX86) Close() error {
	err := n.vm.Close()
	for _, ram := range n.allocations {
		err = errors.Join(err, unix.Munmap(ram))
	}
	n.allocations = nil
	if !n.borrowed {
		for _, thread := range n.threads {
			thread.close()
		}
	}
	return err
}

func NewX86(ctx context.Context) (X86, error) {
	cpus, err := NewX86WithCPUs(ctx, 1)
	if err != nil {
		return nil, err
	}
	return cpus[0], nil
}

// NewX86WithCPUs creates one shared-memory machine. CPU0 owns memory and Close;
// the remaining entries are borrowed CPU views. Each CPU's methods must be
// serialized with its execution, but distinct CPUs may execute concurrently.
// Each vCPU retains one locked OS thread through initialization, execution,
// state access, completion and teardown (not physical-core affinity).
// All CPUs and concurrent IRQ delivery must be joined before CPU0.Close.
func NewX86WithCPUs(ctx context.Context, count int) ([]X86, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if count < 1 || count > 64 {
		return nil, fmt.Errorf("CPU count must be 1..64")
	}
	root := &nativeX86{threads: make([]*x86Thread, count)}
	for i := range root.threads {
		root.threads[i] = newX86Thread()
	}
	vm, err := kvm.NewVMWithCPUExecutor(count, func(index int, fn func() error) error { return root.threads[index].call(fn) })
	if err != nil {
		for _, thread := range root.threads {
			thread.close()
		}
		return nil, err
	}
	root.vm = vm
	cpus := make([]X86, count)
	cpus[0] = root
	for i := 1; i < count; i++ {
		cpus[i] = &nativeX86CPU{owner: root, index: i}
	}
	return cpus, nil
}
func (n *nativeX86) MapRAM(base, size uint64) ([]byte, error) {
	if len(n.allocations) != 0 {
		return nil, fmt.Errorf("RAM layout already mapped")
	}
	if size == 0 || size > uint64(^uint(0)>>1) || base > ^uint64(0)-size || (base|size)%4096 != 0 {
		return nil, fmt.Errorf("invalid page-aligned RAM mapping")
	}
	for _, r := range n.mappings {
		if base < r.Address+r.Size && r.Address < base+size {
			return nil, fmt.Errorf("RAM mapping overlaps existing RAM")
		}
	}
	ram, err := n.vm.MapAnonymousMemorySlot(n.slot, size, base)
	if err == nil {
		n.slot++
		n.mappings = append(n.mappings, RAMRegion{Address: base, Size: size})
	}
	return ram, err
}

// LegacyPITIOAPICPin reports the fixed IRQ0 route of KVM's in-kernel IRQ chip.
func (*nativeX86) LegacyPITIOAPICPin() byte { return 0 }

func (n *nativeX86) Cancel() error { n.vm.RequestVCPUExit(0); return nil }
func (n *nativeX86) Run(ctx context.Context) (X86Exit, error) {
	return n.RunUntil(ctx, nil)
}
func (n *nativeX86) RunUntil(ctx context.Context, handle func(X86Exit) (bool, error)) (X86Exit, error) {
	return n.runCPU(ctx, 0, handle)
}

func runX86CPU(ctx context.Context, n *kvm.VM, index int, handle func(X86Exit) (bool, error)) (X86Exit, error) {
	if err := ctx.Err(); err != nil {
		return X86Exit{}, err
	}
	n.SetVCPUTID(index, unix.Gettid())
	defer n.SetVCPUTID(index, 0)
	// Most runs finish at an IO/MMIO exit long before cancellation. Starting
	// and joining a goroutine for every VGA access forces scheduler handoffs
	// in the hottest device path. AfterFunc runs a goroutine only if cancelled.
	joined := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		n.RequestVCPUExit(index)
		close(joined)
	})
	defer func() {
		if !stop() {
			// A late callback must not interrupt a subsequent run or race Close.
			<-joined
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return X86Exit{}, err
		}
		var ex kvm.Exit
		err := n.RunVCPUContext(ctx, index, &ex)
		if errors.Is(err, unix.EINTR) {
			return X86Exit{}, ctx.Err()
		}
		if err != nil {
			return X86Exit{}, err
		}
		if ex.Reason == kvm.ExitRDMSR || ex.Reason == kvm.ExitWRMSR {
			if err := n.CompleteFallbackMSR(index); err != nil {
				return X86Exit{}, err
			}
			continue
		}
		if ex.Reason == 27 { // KVM_EXIT_HYPERV
			if err := n.CompleteHyperVExit(index); err != nil {
				return X86Exit{}, err
			}
			continue
		}
		ret := X86Exit{Reason: uint32(ex.Reason)}
		if ex.Reason == kvm.ExitUnknown {
			return X86Exit{}, fmt.Errorf("unknown KVM hardware exit")
		}
		if ex.Reason == kvm.ExitIO {
			ret.Port, ret.Size, ret.Count, ret.Write, ret.Data = ex.IO.Port, ex.IO.Size, ex.IO.Count, ex.IO.Write, ex.IO.Data
		} else if ex.Reason == kvm.ExitMMIO {
			if ex.MMIO.Len == 0 || ex.MMIO.Len > 8 {
				return X86Exit{}, fmt.Errorf("invalid KVM MMIO width %d", ex.MMIO.Len)
			}
			ret.Address, ret.Size, ret.Write = ex.MMIO.Addr, uint8(ex.MMIO.Len), ex.MMIO.Write
			ret.Data = append([]byte(nil), ex.MMIO.Data[:ex.MMIO.Len]...)
		}
		if handle == nil {
			return ret, nil
		}
		handled, err := handle(ret)
		if err != nil || !handled {
			return ret, err
		}
	}
}

func NewX86Board(ctx context.Context) (X86Board, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	thread := newX86Thread()
	vm, err := kvm.NewBoardVM(func(_ int, fn func() error) error { return thread.call(fn) })
	if err != nil {
		thread.close()
		return nil, err
	}
	return &nativeX86Board{nativeX86: &nativeX86{vm: vm, threads: []*x86Thread{thread}}}, nil
}

type nativeX86Board struct{ *nativeX86 }

func (b *nativeX86Board) RequestInterruptWindow(enable bool) bool {
	return b.vm.RequestInterruptWindow(enable)
}
func (b *nativeX86Board) InjectVector(vector byte, nmi bool) error {
	return b.threads[0].call(func() error { return b.vm.InjectVector(vector, nmi) })
}
