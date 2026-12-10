package virgl

import (
	"errors"
	"fmt"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const hostGLLibrary = "/System/Library/Frameworks/OpenGL.framework/OpenGL"

var errDarwinAcceleratedOpenGLUnavailable = errors.New("create accelerated VirGL pixel format")

const (
	nsOpenGLPFAAccelerated       = 73
	nsOpenGLPFAColorSize         = 8
	nsOpenGLPFADepthSize         = 12
	nsOpenGLPFAStencilSize       = 13
	nsOpenGLPFAOpenGLProfile     = 99
	nsOpenGLProfileVersion41Core = 0x4100
)

func withHostContext(shareContext, sharePixelFormat uintptr, run func(func())) error {
	if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_GLOBAL|purego.RTLD_LAZY); err != nil {
		return fmt.Errorf("load AppKit for VirGL: %w", err)
	}
	alloc := objc.RegisterName("alloc")
	initSelector := objc.RegisterName("init")
	release := objc.RegisterName("release")
	initWithAttributes := objc.RegisterName("initWithAttributes:")
	initWithFormat := objc.RegisterName("initWithFormat:shareContext:")
	makeCurrent := objc.RegisterName("makeCurrentContext")
	clearCurrent := objc.RegisterName("clearCurrentContext")

	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(alloc)
	pool = pool.Send(initSelector)
	if pool == 0 {
		return errors.New("create VirGL autorelease pool")
	}
	defer pool.Send(release)

	attributes := []uint32{
		nsOpenGLPFAAccelerated,
		nsOpenGLPFAColorSize, 24,
		nsOpenGLPFADepthSize, 24,
		nsOpenGLPFAStencilSize, 8,
		nsOpenGLPFAOpenGLProfile, nsOpenGLProfileVersion41Core,
		0,
	}
	format := objc.ID(sharePixelFormat)
	if format == 0 {
		format = objc.ID(objc.GetClass("NSOpenGLPixelFormat")).Send(alloc)
		format = format.Send(initWithAttributes, unsafe.Pointer(&attributes[0]))
		if format == 0 {
			return errDarwinAcceleratedOpenGLUnavailable
		}
		defer format.Send(release)
	}

	context := objc.ID(objc.GetClass("NSOpenGLContext")).Send(alloc)
	context = context.Send(initWithFormat, format, objc.ID(shareContext))
	if context == 0 {
		return errors.New("create VirGL OpenGL 4.1 context")
	}
	defer context.Send(release)
	context.Send(makeCurrent)

	defer objc.ID(objc.GetClass("NSOpenGLContext")).Send(clearCurrent)
	run(func() { context.Send(makeCurrent) })
	return nil
}
