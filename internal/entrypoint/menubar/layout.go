package menubar

import "math"

type rect struct {
	x, y, width, height float64
}

type notchLayout struct {
	notch, left, right rect
}

// AppKit provides the unobscured area widths in screen points. Anchor them to
// the screen frame so that secondary displays with nonzero origins work too.
func layoutNotch(screen rect, safeTop, auxLeft, auxRight, leftContent, rightContent, scale float64) notchLayout {
	if safeTop <= 0 || safeTop > screen.height || auxLeft <= 0 || auxRight <= 0 ||
		auxLeft+auxRight >= screen.width {
		return notchLayout{}
	}
	top := screen.y + screen.height
	if scale <= 0 {
		scale = 1
	}
	pixel := func(value float64) float64 { return math.Round(value*scale) / scale }
	leftEdge, rightEdge := pixel(screen.x+auxLeft), pixel(screen.x+screen.width-auxRight)
	bottom := pixel(top - safeTop)
	notch := rect{x: leftEdge, y: bottom, width: rightEdge - leftEdge, height: pixel(top) - bottom}
	leftWidth := min(leftEdge-pixel(screen.x), pixel(max(0, leftContent)))
	rightWidth := min(pixel(screen.x+screen.width)-rightEdge, pixel(max(0, rightContent)))
	return notchLayout{
		notch: notch,
		left:  rect{x: notch.x - leftWidth, y: notch.y, width: leftWidth, height: notch.height},
		right: rect{x: rightEdge, y: notch.y, width: rightWidth, height: notch.height},
	}
}

type widgetDisplay struct {
	id      uint32
	notched bool
}

type widgetPlacement struct {
	display uint32
	restore uint32
	notched bool
}

func chooseWidgetDisplay(displays []widgetDisplay, main uint32, previous widgetPlacement) widgetPlacement {
	var current, preferred widgetDisplay
	for _, display := range displays {
		if display.id == previous.restore && display.notched {
			return widgetPlacement{display: display.id, notched: true}
		}
		if display.id == previous.display {
			current = display
		}
		if preferred.id == 0 || display.id == main {
			preferred = display
		}
	}
	if current.id == 0 {
		if previous.notched && previous.restore == 0 {
			previous.restore = previous.display
		}
		current = preferred
	}
	return widgetPlacement{display: current.id, restore: previous.restore, notched: current.notched}
}
