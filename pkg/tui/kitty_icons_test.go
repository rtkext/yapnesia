package tui

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"regexp"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func TestKittyIconsWaitForVirtualPlacementAndUploadAcknowledgment(t *testing.T) {
	icon := image.NewRGBA(image.Rect(0, 0, 8, 6))
	draw.Draw(icon, icon.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	var asset bytes.Buffer
	if err := png.Encode(&asset, icon); err != nil {
		t.Fatal(err)
	}
	idsIn := regexp.MustCompile(`\b[iI]=(\d+)`)
	ids := func(t *testing.T, cmd tea.Cmd, count int) []int {
		t.Helper()
		if cmd == nil {
			t.Fatal("expected graphics command")
		}
		sequence := cmd().(tea.RawMsg).Msg.(string)
		matches := idsIn.FindAllStringSubmatch(sequence, -1)
		if len(matches) != count {
			t.Fatalf("expected %d image IDs, got %q", count, sequence)
		}
		result := make([]int, 0, count)
		for _, match := range matches {
			id, _ := strconv.Atoi(match[1])
			result = append(result, id)
		}
		return result
	}
	reply := func(id int, extra string) tea.Msg {
		var decoder uv.EventDecoder
		_, event := decoder.Decode([]byte("\x1b_Gi=" + strconv.Itoa(id) + extra + ";OK\x1b\\"))
		return event
	}
	for _, tt := range []struct {
		name, terminal, program, version string
		virtual, wantIcon                bool
	}{
		{name: "reported placement capability", terminal: "Other", virtual: true, wantIcon: true},
		{name: "Ghostty without feature query", terminal: "Ghostty 1.3.1", wantIcon: true},
		{name: "Kitty without feature query", terminal: "kitty(0.39.1)", wantIcon: true},
		{name: "Kaku at the minimum supported version", terminal: "WezTerm 0.28.0", program: "Kaku", version: "0.28.0", wantIcon: true},
		{name: "installed Kaku", terminal: "WezTerm 0.30.0", program: "Kaku", version: "0.30.0", wantIcon: true},
		{name: "old Kaku", terminal: "WezTerm 0.27.1", program: "Kaku", version: "0.27.1"},
		{name: "version mismatch", terminal: "WezTerm 0.30.0", program: "Kaku", version: "0.29.0"},
		{name: "ordinary WezTerm", terminal: "WezTerm 0.30.0", program: "WezTerm", version: "0.30.0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("TERM_PROGRAM", tt.program)
			t.Setenv("TERM_PROGRAM_VERSION", tt.version)
			var icons KittyIcons
			icons.Register("agent", asset.Bytes())
			icons.SetEnabled(true)
			probe := ids(t, icons.Update(tea.ColorProfileMsg{Profile: colorprofile.TrueColor}), 2)
			if cmd := icons.Update(tea.TerminalVersionMsg{Name: tt.terminal}); cmd != nil {
				t.Fatal("terminal identity alone must not trigger an upload")
			}
			icons.Update(uv.CellSizeEvent{Width: 16, Height: 38})
			upload := icons.Update(reply(probe[0], ""))
			if tt.virtual {
				upload = icons.Update(reply(probe[1], ",e=T,U=1"))
			}
			if mark, _ := icons.Placeholder("agent"); mark != "" {
				t.Fatal("unconfirmed image should not replace the letter")
			}
			if !tt.wantIcon {
				if upload != nil {
					t.Fatal("basic image support does not imply virtual placement support")
				}
				return
			}
			imageID := ids(t, upload, 1)[0]
			sequence := upload().(tea.RawMsg).Msg.(string)
			_, payload, _ := strings.Cut(strings.TrimSuffix(sequence, "\x1b\\"), ";")
			uploaded, err := png.Decode(base64.NewDecoder(base64.StdEncoding, strings.NewReader(payload)))
			if err != nil {
				t.Fatalf("uploaded icon is not a PNG: %v", err)
			}
			if tt.program == "Kaku" {
				if uploaded.Bounds().Size() != image.Pt(8, 19) {
					t.Fatalf("Kaku should receive an icon padded to the cell ratio, got %v", uploaded.Bounds())
				}
				for y := 0; y < 19; y++ {
					_, _, _, a := uploaded.At(4, y).RGBA()
					if (a != 0) != (y >= 6 && y < 12) {
						t.Fatalf("Kaku icon not centered at row %d: alpha %d", y, a)
					}
				}
				number := imageID
				imageID = 0x23456
				if !strings.Contains(sequence, ",I="+strconv.Itoa(number)) || strings.Contains(sequence, ",i=") {
					t.Fatalf("Kaku acknowledges uploads by image number, got %q", sequence)
				}
				icons.Update(reply(imageID, ",I="+strconv.Itoa(number+1)))
				if mark, _ := icons.Placeholder("agent"); mark != "" {
					t.Fatal("an unrelated image number must not enable the placeholder")
				}
				icons.Update(reply(imageID, ",I="+strconv.Itoa(number)))
			} else {
				if uploaded.Bounds() != icon.Bounds() {
					t.Fatalf("terminals with centered placement should receive the original icon, got %v", uploaded.Bounds())
				}
				icons.Update(reply(imageID, ""))
			}
			mark, fg := icons.Placeholder("agent")
			if ansi.StringWidth(mark) != 1 || fg == nil {
				t.Fatalf("expected one colored placeholder cell, got %q and %v", mark, fg)
			}
			r, g, b, _ := fg.RGBA()
			if got := int(r>>8)<<16 | int(g>>8)<<8 | int(b>>8); got != imageID {
				t.Fatalf("placeholder points to image %d, want %d", got, imageID)
			}
			icons.SetEnabled(false)
			if mark, _ := icons.Placeholder("agent"); mark != "" {
				t.Fatal("disabled widget should not emit placeholders")
			}
			if sequence := icons.Delete()().(tea.RawMsg).Msg.(string); !strings.Contains(sequence, "a=d,d=I") || ids(t, icons.Delete(), 1)[0] != imageID {
				t.Fatalf("should delete only the uploaded image, got %q", sequence)
			}
		})
	}
}
