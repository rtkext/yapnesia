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
	"time"
	"unsafe"

	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/entrypoint/quotaview"
)

// These intents are installed and called only on the AppKit thread.
var sessionRefresh, quotaExpansions chan<- struct{}

// AppKit must run on the process's initial thread, not an arbitrary OS thread.
func init() { runtime.LockOSThread() }

func Run(ctx context.Context, frames <-chan usecases.DaemonUsageSnapshot, overview, sessions chan<- struct{}, brands []entity.AgentBrand, ready func()) error {
	if C.pthread_main_np() == 0 {
		return errors.New("the quota widget must run on the main thread")
	}
	if ctx.Err() != nil {
		return nil
	}
	if C.yapnesia_quota_panel_prepare() == 0 {
		return errors.New("the quota widget requires a graphical macOS session")
	}
	marks := make(map[entity.SessionSource]string, len(brands))
	for _, brand := range brands {
		marks[brand.Source] = brand.Mark
		mark, name, svg := C.CString(brand.Mark), C.CString(brand.Name), C.CString(brand.LogoSVG)
		C.yapnesia_quota_panel_register_brand(mark, name, svg)
		C.free(unsafe.Pointer(svg))
		C.free(unsafe.Pointer(name))
		C.free(unsafe.Pointer(mark))
	}
	mark := func(source entity.SessionSource) string { return marks[source] }
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	sessionRefresh, quotaExpansions = sessions, overview
	defer func() { sessionRefresh, quotaExpansions = nil, nil }()
	go func() {
		defer close(done)
		defer C.yapnesia_quota_panel_stop()
		for {
			select {
			case <-ctx.Done():
				return
			case frame, open := <-frames:
				if !open {
					return
				}
				rows := usageDisplay(frame.Sessions)
				updateUsagePanel(brands, marks, rows, frame.Rates, frame.UsageFailed)
				funds := quotaview.OpenRouterLine(frame.Funds.Kind, frame.Funds.Value, frame.Funds.Stale)
				updatePanel(quotaWings(frame.Providers, frame.Rates, mark), quotaOverview(frame.Providers, time.Now(), mark), funds, frame.Idle)
			}
		}
	}()
	ready()
	C.yapnesia_quota_panel_run()
	cancel()
	<-done
	return nil
}

//export yapnesia_refresh_sessions
func yapnesia_refresh_sessions() {
	select {
	case sessionRefresh <- struct{}{}:
	default:
	}
}

//export yapnesia_expand_quota
func yapnesia_expand_quota() {
	select {
	case quotaExpansions <- struct{}{}:
	default:
	}
}

func updateUsagePanel(brands []entity.AgentBrand, marks map[entity.SessionSource]string, rows []sessionRateRow, totals map[entity.SessionSource]float64, failed bool) {
	nativeTotals := make([]C.YapnesiaUsageTotal, 0, len(brands))
	for _, brand := range brands {
		if rate, ok := totals[brand.Source]; ok {
			nativeTotals = append(nativeTotals, C.YapnesiaUsageTotal{mark: C.CString(brand.Mark), number: C.CString(formatRate(rate))})
		}
	}
	nativeRows := make([]C.YapnesiaSessionRate, len(rows))
	for i, row := range rows {
		nativeRows[i] = C.YapnesiaSessionRate{
			mark: C.CString(marks[row.source]), title: C.CString(row.title), number: C.CString(row.number), fill: C.double(row.fill),
		}
	}
	var nativeFailed C.int
	if failed {
		nativeFailed = 1
	}
	C.yapnesia_quota_panel_update_usage(unsafe.SliceData(nativeRows), C.int(len(nativeRows)),
		unsafe.SliceData(nativeTotals), C.int(len(nativeTotals)), nativeFailed)
	for _, row := range nativeRows {
		C.free(unsafe.Pointer(row.mark))
		C.free(unsafe.Pointer(row.title))
		C.free(unsafe.Pointer(row.number))
	}
	for _, total := range nativeTotals {
		C.free(unsafe.Pointer(total.mark))
		C.free(unsafe.Pointer(total.number))
	}
}

func updatePanel(wings [2]quotaWing, sections []quotaSection, funds string, idle bool) {
	var native [2]C.YapnesiaQuotaWing
	for i, wing := range wings {
		native[i] = C.YapnesiaQuotaWing{
			mark: C.CString(wing.mark), period: C.CString(wing.period),
			remaining: C.double(wing.remaining),
		}
		if wing.stale {
			native[i].stale = 1
		}
		if wing.activityOnly {
			native[i].activityOnly = 1
		}
	}
	nativeSections := make([]C.YapnesiaQuotaSection, len(sections))
	var nativeDetails []C.YapnesiaQuotaDetail
	for i, section := range sections {
		nativeSections[i] = C.YapnesiaQuotaSection{mark: C.CString(section.mark), resetCredits: C.CString(section.resetCredits),
			start: C.int(len(nativeDetails)), count: C.int(len(section.rows))}
		if section.stale {
			nativeSections[i].stale = 1
		}
		for _, row := range section.rows {
			detail := C.YapnesiaQuotaDetail{group: C.CString(row.group), period: C.CString(row.period), reset: C.CString(row.reset)}
			if row.remaining != nil {
				detail.known = 1
				detail.remaining = C.double(*row.remaining)
			}
			nativeDetails = append(nativeDetails, detail)
		}
	}
	nativeBudget := C.CString(funds)
	var nativeIdle C.int
	if idle {
		nativeIdle = 1
	}
	C.yapnesia_quota_panel_update(native[0], native[1],
		unsafe.SliceData(nativeSections), C.int(len(nativeSections)), unsafe.SliceData(nativeDetails), nativeBudget, nativeIdle)
	C.free(unsafe.Pointer(nativeBudget))
	for _, wing := range native {
		C.free(unsafe.Pointer(wing.mark))
		C.free(unsafe.Pointer(wing.period))
	}
	for _, section := range nativeSections {
		C.free(unsafe.Pointer(section.mark))
		C.free(unsafe.Pointer(section.resetCredits))
	}
	for _, detail := range nativeDetails {
		C.free(unsafe.Pointer(detail.group))
		C.free(unsafe.Pointer(detail.period))
		C.free(unsafe.Pointer(detail.reset))
	}
}

func fromNative(r C.YapnesiaRect) rect {
	return rect{x: float64(r.x), y: float64(r.y), width: float64(r.width), height: float64(r.height)}
}

func toNative(r rect) C.YapnesiaRect {
	return C.YapnesiaRect{x: C.double(r.x), y: C.double(r.y), width: C.double(r.width), height: C.double(r.height)}
}

//export yapnesia_notch_layout
func yapnesia_notch_layout(screen C.YapnesiaRect, safeTop, auxLeft, auxRight, leftContent, rightContent, scale C.double) C.YapnesiaNotchLayout {
	layout := layoutNotch(fromNative(screen), float64(safeTop), float64(auxLeft), float64(auxRight),
		float64(leftContent), float64(rightContent), float64(scale))
	return C.YapnesiaNotchLayout{notch: toNative(layout.notch), left: toNative(layout.left), right: toNative(layout.right)}
}

//export yapnesia_widget_placement
func yapnesia_widget_placement(native *C.YapnesiaWidgetDisplay, count C.int, main C.uint32_t, previous C.YapnesiaWidgetPlacement) C.YapnesiaWidgetPlacement {
	displays := make([]widgetDisplay, 0, int(count))
	for _, display := range unsafe.Slice(native, int(count)) {
		displays = append(displays, widgetDisplay{id: uint32(display.id), notched: display.notched != 0})
	}
	placement := chooseWidgetDisplay(displays, uint32(main),
		widgetPlacement{display: uint32(previous.display), restore: uint32(previous.restore), notched: previous.notched != 0})
	result := C.YapnesiaWidgetPlacement{display: C.uint32_t(placement.display), restore: C.uint32_t(placement.restore)}
	if placement.notched {
		result.notched = 1
	}
	return result
}
