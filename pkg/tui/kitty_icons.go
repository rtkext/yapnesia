package tui

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
)

type kittyIcon struct {
	png    []byte
	id     int
	number int
	ready  bool
}

// KittyIcons uploads one-cell icons for terminals with virtual placement support.
// Placeholders are rendered as ordinary cells, so they follow the layout on redraw.
type KittyIcons struct {
	icons           map[string]*kittyIcon
	probe           int
	enabled, rgb    bool
	graphics, cells bool
	knownTerminal   bool
	kaku            bool
	cellAspect      float64
	uploaded        bool
}

// Register adds a small PNG prepared from the original artwork.
func (k *KittyIcons) Register(key string, png []byte) {
	// An icon must fit in a single 4096-byte base64 payload.
	if len(png) == 0 || base64.StdEncoding.EncodedLen(len(png)) > 4096 {
		return
	}
	if k.icons == nil {
		k.icons = make(map[string]*kittyIcon)
	}
	k.icons[key] = &kittyIcon{png: png}
}

func (k *KittyIcons) SetEnabled(enabled bool) tea.Cmd {
	k.enabled = enabled
	return k.advance()
}

func (k *KittyIcons) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.ColorProfileMsg:
		k.rgb = msg.Profile == colorprofile.TrueColor
	case uv.CellSizeEvent:
		if msg.Width > 0 && msg.Height > 0 {
			k.cellAspect = float64(msg.Height) / float64(msg.Width)
		}
	case tea.TerminalVersionMsg:
		name := strings.ToLower(msg.Name)
		var major, minor int
		n, _ := fmt.Sscanf(name, "kitty(%d.%d", &major, &minor)
		k.kaku = kakuSupportsPlacement(name)
		k.knownTerminal = strings.HasPrefix(name, "ghostty ") || strings.HasPrefix(name, "ghostty(") ||
			(n == 2 && (major > 0 || minor >= 28)) || k.kaku
	case uv.KittyGraphicsEvent:
		if k.probe == 0 {
			return nil
		}
		ok := string(msg.Payload) == "OK"
		if number := msg.Options.Number; number > 0 {
			for _, icon := range k.icons {
				if icon.number == number {
					if id := msg.Options.ID; id > 0 && uint64(id) < 1<<32 {
						icon.id, icon.ready = id, ok
					}
					break
				}
			}
			return nil
		}
		switch msg.Options.ID {
		case k.probe:
			k.graphics = ok
		case k.probe + 1:
			k.cells = ok && msg.Options.VirtualPlacement
		default:
			for _, icon := range k.icons {
				if icon.id != 0 && msg.Options.ID == icon.id {
					icon.ready = ok
				}
			}
		}
	default:
		return nil
	}
	return k.advance()
}

func kakuSupportsPlacement(name string) bool {
	// Kaku reports itself as WezTerm via XTVERSION, but sets its own program and version in the environment.
	version, ok := strings.CutPrefix(name, "wezterm ")
	if !ok || !strings.EqualFold(os.Getenv("TERM_PROGRAM"), "Kaku") || version != os.Getenv("TERM_PROGRAM_VERSION") {
		return false
	}
	var major, minor, patch int
	n, _ := fmt.Sscanf(version, "%d.%d.%d", &major, &minor, &patch)
	return n == 3 && major >= 0 && minor >= 0 && patch >= 0 &&
		version == fmt.Sprintf("%d.%d.%d", major, minor, patch) && (major > 0 || minor >= 28)
}

func (k *KittyIcons) advance() tea.Cmd {
	if !k.enabled || !k.rgb || len(k.icons) == 0 {
		return nil
	}
	if k.probe == 0 {
		// Use RGB-sized ids; the foreground of a placeholder encodes its image id.
		k.probe = 1 + rand.IntN(1<<23)
		basic := ansi.KittyGraphics([]byte("AAAA"), "a=q", "f=24", "s=1", "v=1", kittyID(k.probe))
		virtual := ansi.KittyGraphics(nil, "a=q", "e=T", "U=1", kittyID(k.probe+1))
		query := ansi.RequestNameVersion
		if strings.EqualFold(os.Getenv("TERM_PROGRAM"), "Kaku") {
			query += ansi.WindowOp(16) // Ask for cell pixels before the graphics probe triggers the upload.
		}
		return tea.Raw(query + basic + virtual)
	}
	if k.uploaded || !(k.cells || k.graphics && k.knownTerminal) {
		return nil
	}
	k.uploaded = true
	var output strings.Builder
	id := k.probe + 2
	for _, icon := range k.icons {
		key := kittyID(id)
		artwork := icon.png
		if k.kaku {
			// Kaku only acknowledges uploads requested by number, returning its own image id.
			icon.number, key = id, "I="+strconv.Itoa(id)
			artwork = centerKakuIcon(artwork, k.cellAspect)
		} else {
			icon.id = id
		}
		id++
		output.WriteString(ansi.KittyGraphics(
			base64.StdEncoding.AppendEncode(nil, artwork), "a=T", "f=100", "U=1", "c=1", "r=1", key))
	}
	return tea.Raw(output.String())
}

func centerKakuIcon(data []byte, aspect float64) []byte {
	if !(aspect >= 0.25 && aspect <= 4) {
		aspect = 2.4 // shortcut: approximate Kaku's default aspect when it doesn't report cell pixels.
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || max(config.Width, config.Height) > 64 {
		return data
	}
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return data
	}
	size := src.Bounds().Size()
	width := max(size.X, int(math.Round(float64(size.Y)/aspect)))
	height := max(size.Y, int(math.Round(float64(size.X)*aspect)))
	if width == size.X && height == size.Y {
		return data
	}
	// Kaku fits the image but anchors it at the top left. Transparent margins make it fill the cell.
	dst := image.NewNRGBA(image.Rect(0, 0, width, height))
	offset := image.Pt((width-size.X)/2, (height-size.Y)/2)
	draw.Draw(dst, image.Rectangle{Min: offset, Max: offset.Add(size)}, src, src.Bounds().Min, draw.Src)
	var output bytes.Buffer
	if err := png.Encode(&output, dst); err != nil || base64.StdEncoding.EncodedLen(output.Len()) > 4096 {
		return data
	}
	return output.Bytes()
}

// Placeholder returns a styled cell only after the terminal acknowledged its image.
func (k KittyIcons) Placeholder(key string) (string, color.Color) {
	icon := k.icons[key]
	if !k.enabled || !k.rgb || icon == nil || !icon.ready {
		return "", nil
	}
	mark := []rune{kitty.Placeholder, kitty.Diacritic(0), kitty.Diacritic(0)}
	if high := icon.id >> 24; high != 0 {
		mark = append(mark, kitty.Diacritic(high))
	}
	return string(mark), color.RGBA{R: uint8(icon.id >> 16), G: uint8(icon.id >> 8), B: uint8(icon.id), A: 255}
}

// Delete releases only the images uploaded by this widget.
func (k KittyIcons) Delete() tea.Cmd {
	var output strings.Builder
	for _, icon := range k.icons {
		if icon.id != 0 {
			output.WriteString(ansi.KittyGraphics(nil, "a=d", "d=I", "q=2", kittyID(icon.id)))
		}
	}
	if output.Len() == 0 {
		return nil
	}
	return tea.Raw(output.String())
}

func kittyID(id int) string { return "i=" + strconv.Itoa(id) }
