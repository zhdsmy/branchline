//go:build darwin

package app

// The screenshot suite's symbol-name check on darwin: whether the system
// has an SF Symbol of a name, asked of AppKit with no rasterization. Only
// existence matters — the answer does not depend on the host display, its
// backing scale or its color profile, because nothing is ever drawn.

import (
	"runtime"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

var (
	symSelImage   = objc.RegisterName("imageWithSystemSymbolName:accessibilityDescription:")
	symSelAlloc   = objc.RegisterName("alloc")
	symSelInit    = objc.RegisterName("initWithBytes:length:encoding:")
	symSelRelease = objc.RegisterName("release")
)

const symUTF8Encoding = 4

// screenshotSystemSymbolExists reports whether the check is meaningful on
// this platform and, where it is, whether the system has an SF Symbol
// named name. The lookup sends one message to NSImage inside an
// autorelease pool on a locked thread, as upstream's rasterizer does, and
// never asks for pixels.
func screenshotSystemSymbolExists(name string) (checkable, exists bool) {
	libobjc, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return false, false
	}
	poolPush, err := purego.Dlsym(libobjc, "objc_autoreleasePoolPush")
	if err != nil {
		return false, false
	}
	poolPop, err := purego.Dlsym(libobjc, "objc_autoreleasePoolPop")
	if err != nil {
		return false, false
	}
	if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
		return false, false
	}
	cls := objc.GetClass("NSImage")
	if cls == 0 {
		return false, false
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	p, _, _ := purego.SyscallN(poolPush)
	defer purego.SyscallN(poolPop, p)

	b := append([]byte(name), 0)
	str := objc.Send[objc.ID](objc.Send[objc.ID](objc.ID(objc.GetClass("NSString")), symSelAlloc), symSelInit,
		unsafe.Pointer(&b[0]), uintptr(len(name)), uintptr(symUTF8Encoding))
	runtime.KeepAlive(b)
	if str != 0 {
		defer objc.Send[objc.ID](str, symSelRelease)
	}
	img := objc.Send[objc.ID](objc.ID(cls), symSelImage, str, objc.ID(0))
	return true, img != 0
}
