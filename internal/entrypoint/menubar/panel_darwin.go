//go:build darwin && cgo

package menubar

/*
#cgo LDFLAGS: -framework AppKit -framework QuartzCore
#include <pthread.h>
#include <stdlib.h>
#include "panel.h"
*/
import "C"

import (
	"context"
	"errors"
	"runtime"
	"unsafe"
)

// AppKit must run on the process's initial thread, not an arbitrary OS thread.
func init() { runtime.LockOSThread() }

func Run(ctx context.Context, providers ...Provider) error {
	if C.pthread_main_np() == 0 {
		return errors.New("the quota widget must run on the main thread")
	}
	if ctx.Err() != nil {
		return nil
	}
	if C.ass_quota_panel_prepare() == 0 {
		return errors.New("the quota widget requires a graphical macOS session")
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		pollQuotas(ctx, providers, updatePanel)
		C.ass_quota_panel_stop()
	}()
	C.ass_quota_panel_run()
	cancel()
	<-done
	return nil
}

func updatePanel(wings [2]string) {
	left, right := C.CString(wings[0]), C.CString(wings[1])
	C.ass_quota_panel_update(left, right)
	C.free(unsafe.Pointer(left))
	C.free(unsafe.Pointer(right))
}

//export ass_notch_layout
func ass_notch_layout(screen C.AssRect, visibleTop, safeTop, auxLeft, auxRight C.double) C.AssNotchLayout {
	layout := layoutNotch(rect{x: float64(screen.x), y: float64(screen.y), width: float64(screen.width), height: float64(screen.height)},
		float64(visibleTop), float64(safeTop), float64(auxLeft), float64(auxRight))
	toNative := func(r rect) C.AssRect {
		return C.AssRect{x: C.double(r.x), y: C.double(r.y), width: C.double(r.width), height: C.double(r.height)}
	}
	result := C.AssNotchLayout{notch: toNative(layout.notch), left: toNative(layout.left), right: toNative(layout.right)}
	if layout.virtual {
		result.isVirtual = 1
	}
	return result
}
