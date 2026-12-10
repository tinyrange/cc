//go:build linux && (amd64 || arm64)

package virgl

import (
	"errors"
	"fmt"
	"sync"

	"github.com/ebitengine/purego"
)

const hostGLLibrary = "libGL.so.1"

// EGL 1.5 and EGL_MESA_platform_surfaceless provide a desktop OpenGL
// context without a window system. Scanout is read back by the GPU device.
const (
	eglPlatformSurfaceless = 0x31dd
	eglOpenGLAPI           = 0x30a2
	eglNone                = 0x3038
	eglSurfaceType         = 0x3033
	eglPbufferBit          = 1
	eglRenderableType      = 0x3040
	eglOpenGLBit           = 8
	eglContextMajor        = 0x3098
	eglContextMinor        = 0x30fb
	eglContextProfileMask  = 0x30fd
	eglCoreProfileBit      = 1
	eglWidth               = 0x3057
	eglHeight              = 0x3056
)

type eglAPI struct {
	getPlatformDisplay   func(uint32, uintptr, uintptr) uintptr
	initialize           func(uintptr, *int32, *int32) uint32
	terminate            func(uintptr) uint32
	bindAPI              func(uint32) uint32
	chooseConfig         func(uintptr, *int32, *uintptr, int32, *int32) uint32
	createContext        func(uintptr, uintptr, uintptr, *int32) uintptr
	createPbufferSurface func(uintptr, uintptr, *int32) uintptr
	destroySurface       func(uintptr, uintptr) uint32
	destroyContext       func(uintptr, uintptr) uint32
	makeCurrent          func(uintptr, uintptr, uintptr, uintptr) uint32
	releaseThread        func() uint32
	getError             func() uint32
}

var loadEGL = sync.OnceValues(func() (*eglAPI, error) {
	h, err := purego.Dlopen("libEGL.so.1", purego.RTLD_LOCAL|purego.RTLD_NOW)
	if err != nil {
		return nil, fmt.Errorf("load VirGL EGL: %w", err)
	}
	var e eglAPI
	for name, fn := range map[string]any{
		"eglGetPlatformDisplay": &e.getPlatformDisplay, "eglInitialize": &e.initialize, "eglTerminate": &e.terminate,
		"eglBindAPI": &e.bindAPI, "eglChooseConfig": &e.chooseConfig, "eglCreateContext": &e.createContext,
		"eglCreatePbufferSurface": &e.createPbufferSurface, "eglDestroySurface": &e.destroySurface,
		"eglDestroyContext": &e.destroyContext, "eglMakeCurrent": &e.makeCurrent, "eglReleaseThread": &e.releaseThread, "eglGetError": &e.getError,
	} {
		address, err := purego.Dlsym(h, name)
		if err != nil {
			_ = purego.Dlclose(h)
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		purego.RegisterFunc(fn, address)
	}
	return &e, nil
})

var eglDisplay struct {
	sync.Mutex
	handle uintptr
	users  int
}

func (e *eglAPI) failure(op string) error {
	return fmt.Errorf("VirGL %s: EGL error %#x", op, e.getError())
}
func (e *eglAPI) acquireDisplay() (uintptr, error) {
	eglDisplay.Lock()
	defer eglDisplay.Unlock()
	if eglDisplay.users == 0 {
		d := e.getPlatformDisplay(eglPlatformSurfaceless, 0, 0)
		if d == 0 || e.initialize(d, nil, nil) == 0 {
			return 0, e.failure("initialize surfaceless display")
		}
		eglDisplay.handle = d
	}
	eglDisplay.users++
	return eglDisplay.handle, nil
}
func (e *eglAPI) releaseDisplay() {
	eglDisplay.Lock()
	defer eglDisplay.Unlock()
	eglDisplay.users--
	if eglDisplay.users == 0 {
		e.terminate(eglDisplay.handle)
		eglDisplay.handle = 0
	}
}

func withHostContext(shareContext, sharePixelFormat uintptr, run func(func())) error {
	if shareContext != 0 || sharePixelFormat != 0 {
		return errors.New("shared presentation contexts require Darwin")
	}
	e, err := loadEGL()
	if err != nil {
		return err
	}
	defer e.releaseThread()
	display, err := e.acquireDisplay()
	if err != nil {
		return err
	}
	defer e.releaseDisplay()
	if e.bindAPI(eglOpenGLAPI) == 0 {
		return e.failure("bind OpenGL API")
	}
	var config uintptr
	var count int32
	attrs := [...]int32{eglRenderableType, eglOpenGLBit, eglSurfaceType, eglPbufferBit, eglNone}
	if e.chooseConfig(display, &attrs[0], &config, 1, &count) == 0 {
		return e.failure("choose OpenGL configuration")
	}
	if count != 1 {
		return errors.New("VirGL EGL has no OpenGL pbuffer configuration")
	}
	ctxAttrs := [...]int32{eglContextMajor, 4, eglContextMinor, 1, eglContextProfileMask, eglCoreProfileBit, eglNone}
	context := e.createContext(display, config, 0, &ctxAttrs[0])
	if context == 0 {
		return e.failure("create OpenGL 4.1 core context")
	}
	defer e.destroyContext(display, context)
	size := [...]int32{eglWidth, 1, eglHeight, 1, eglNone}
	surface := e.createPbufferSurface(display, config, &size[0])
	if surface == 0 {
		return e.failure("create pbuffer")
	}
	defer e.destroySurface(display, surface)
	if e.makeCurrent(display, surface, surface, context) == 0 {
		return e.failure("make context current")
	}
	defer e.makeCurrent(display, 0, 0, 0)
	// The dispatcher owns this OS thread for the lifetime of the context.
	run(func() {})
	return nil
}
