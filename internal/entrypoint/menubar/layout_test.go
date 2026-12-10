package menubar

import "testing"

func TestNotchLayout(t *testing.T) {
	tests := []struct {
		name                       string
		screen                     rect
		safeTop, auxLeft, auxRight float64
		want                       notchLayout
	}{
		{
			name:    "offset display with asymmetric notch",
			screen:  rect{x: -1800, y: 300, width: 1500, height: 900},
			safeTop: 32, auxLeft: 620, auxRight: 700,
			want: notchLayout{
				notch: rect{x: -1180, y: 1168, width: 180, height: 32},
				left:  rect{x: -1284, y: 1168, width: 104, height: 32},
				right: rect{x: -1000, y: 1168, width: 104, height: 32},
			},
		},
		{
			name:    "width constrained on only one side",
			screen:  rect{width: 320, height: 200},
			safeTop: 20, auxLeft: 58, auxRight: 112,
			want: notchLayout{
				notch: rect{x: 58, y: 180, width: 150, height: 20},
				left:  rect{x: 0, y: 180, width: 58, height: 20},
				right: rect{x: 208, y: 180, width: 104, height: 20},
			},
		},
		{
			name:   "notchless display has no cutout or fake wings",
			screen: rect{x: 200, y: -120, width: 1000, height: 800},
			want:   notchLayout{},
		},
		{
			name:    "invalid notch measurements and hidden menu bar",
			screen:  rect{width: 900, height: 600},
			safeTop: 30, auxLeft: 500, auxRight: 500,
			want: notchLayout{},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := layoutNotch(tc.screen, tc.safeTop, tc.auxLeft, tc.auxRight, 104, 104, 1)
			if got != tc.want {
				t.Fatalf("layout = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestNotchWingsHugTheCutoutAtTheirMeasuredWidths(t *testing.T) {
	screen := rect{x: -1500, y: 120, width: 1500, height: 900}
	got := layoutNotch(screen, 31.7, 620.2, 700.15, 70.2, 88.4, 2)
	want := notchLayout{
		notch: rect{x: -880, y: 988.5, width: 180, height: 31.5},
		left:  rect{x: -950, y: 988.5, width: 70, height: 31.5},
		right: rect{x: -700, y: 988.5, width: 88.5, height: 31.5},
	}
	if got != want {
		t.Fatalf("measured Retina layout = %+v, want %+v", got, want)
	}
	got = layoutNotch(screen, 31.7, 620.2, 700.15, 70.2, 0, 2)
	if got.left != want.left || got.notch != want.notch || got.right.width != 0 {
		t.Fatalf("hiding the right wing should not move the notch or left wing: %+v", got)
	}
}

func TestAutomaticPlacementStaysOnItsDisplayAndReturnsToTheNotch(t *testing.T) {
	external, other := widgetDisplay{id: 1}, widgetDisplay{id: 2}
	builtin, temporary := widgetDisplay{id: 3, notched: true}, widgetDisplay{id: 4, notched: true}
	var placement widgetPlacement
	steps := []struct {
		displays []widgetDisplay
		main     uint32
		want     widgetPlacement
	}{
		{[]widgetDisplay{external, builtin}, 3, widgetPlacement{display: 3, notched: true}},
		{[]widgetDisplay{external, builtin}, 1, widgetPlacement{display: 3, notched: true}},
		{[]widgetDisplay{other, external}, 1, widgetPlacement{display: 1, restore: 3}},
		{[]widgetDisplay{other, external}, 2, widgetPlacement{display: 1, restore: 3}},
		{nil, 0, widgetPlacement{restore: 3}},
		{[]widgetDisplay{temporary}, 0, widgetPlacement{display: 4, restore: 3, notched: true}},
		{[]widgetDisplay{other}, 0, widgetPlacement{display: 2, restore: 3}},
		{[]widgetDisplay{external, other, builtin}, 2, widgetPlacement{display: 3, notched: true}},
	}
	for i, step := range steps {
		placement = chooseWidgetDisplay(step.displays, step.main, placement)
		if placement != step.want {
			t.Fatalf("step %d: %+v, want %+v", i, placement, step.want)
		}
	}
	if got := chooseWidgetDisplay([]widgetDisplay{builtin, external}, 1, widgetPlacement{}); got != (widgetPlacement{display: 1}) {
		t.Fatalf("notchless main display should use the system menu bar: %+v", got)
	}
}
