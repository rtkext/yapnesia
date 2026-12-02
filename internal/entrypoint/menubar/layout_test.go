package menubar

import "testing"

func TestNotchLayout(t *testing.T) {
	tests := []struct {
		name                                   string
		screen                                 rect
		visibleTop, safeTop, auxLeft, auxRight float64
		want                                   notchLayout
	}{
		{
			name:       "offset display with asymmetric notch",
			screen:     rect{x: -1800, y: 300, width: 1500, height: 900},
			visibleTop: 1168, safeTop: 32, auxLeft: 620, auxRight: 700,
			want: notchLayout{
				notch: rect{x: -1180, y: 1168, width: 180, height: 32},
				left:  rect{x: -1284, y: 1168, width: 104, height: 32},
				right: rect{x: -1000, y: 1168, width: 104, height: 32},
			},
		},
		{
			name:       "width constrained on only one side",
			screen:     rect{width: 320, height: 200},
			visibleTop: 180, safeTop: 20, auxLeft: 58, auxRight: 112,
			want: notchLayout{
				notch: rect{x: 58, y: 180, width: 150, height: 20},
				left:  rect{x: 0, y: 180, width: 58, height: 20},
				right: rect{x: 208, y: 180, width: 104, height: 20},
			},
		},
		{
			name:       "notchless display centers the virtual gap",
			screen:     rect{x: 200, y: -120, width: 1000, height: 800},
			visibleTop: 654,
			want: notchLayout{
				virtual: true,
				notch:   rect{x: 688, y: 654, width: 24, height: 26},
				left:    rect{x: 584, y: 654, width: 104, height: 26},
				right:   rect{x: 712, y: 654, width: 104, height: 26},
			},
		},
		{
			name:       "invalid notch measurements and hidden menu bar",
			screen:     rect{width: 900, height: 600},
			visibleTop: 600, safeTop: 30, auxLeft: 500, auxRight: 500,
			want: notchLayout{
				virtual: true,
				notch:   rect{x: 438, y: 576, width: 24, height: 24},
				left:    rect{x: 334, y: 576, width: 104, height: 24},
				right:   rect{x: 462, y: 576, width: 104, height: 24},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := layoutNotch(tc.screen, tc.visibleTop, tc.safeTop, tc.auxLeft, tc.auxRight)
			if got != tc.want {
				t.Fatalf("layout = %+v, want %+v", got, tc.want)
			}
		})
	}
}
