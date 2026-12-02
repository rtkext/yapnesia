package menubar

const (
	notchWingWidth     = 104
	virtualNotchWidth  = 24
	fallbackMenuHeight = 24
)

type rect struct {
	x, y, width, height float64
}

type notchLayout struct {
	notch, left, right rect
	virtual            bool
}

// AppKit provides the unobscured area widths in screen points. Anchor them to
// the screen frame so that secondary displays with nonzero origins work too.
func layoutNotch(screen rect, visibleTop, safeTop, auxLeft, auxRight float64) notchLayout {
	virtual := safeTop <= 0 || safeTop > screen.height || auxLeft <= 0 || auxRight <= 0 ||
		auxLeft+auxRight >= screen.width
	top := screen.y + screen.height
	if virtual {
		auxLeft = (screen.width - min(screen.width, virtualNotchWidth)) / 2
		auxRight = auxLeft
		safeTop = top - visibleTop
		if safeTop <= 0 {
			safeTop = fallbackMenuHeight
		}
		safeTop = min(safeTop, screen.height)
	}
	notch := rect{x: screen.x + auxLeft, y: top - safeTop, width: screen.width - auxLeft - auxRight, height: safeTop}
	leftWidth, rightWidth := min(auxLeft, notchWingWidth), min(auxRight, notchWingWidth)
	return notchLayout{
		notch:   notch,
		left:    rect{x: notch.x - leftWidth, y: notch.y, width: leftWidth, height: notch.height},
		right:   rect{x: notch.x + notch.width, y: notch.y, width: rightWidth, height: notch.height},
		virtual: virtual,
	}
}
