package cli

import (
	"bytes"
	"encoding/xml"
	"image/png"
	"strings"
	"testing"

	"yapnesia/internal/domain/entity"

	"go.uber.org/fx"
)

func TestQuotaProvidersDeclareAgentArtwork(t *testing.T) {
	var brands agentBrands
	app := NewApp(fx.NopLogger, fx.Populate(&brands))
	if err := app.Err(); err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool)
	for source, color := range map[entity.SessionSource]string{
		entity.SessionSourceCodex: "#58A6FF", entity.SessionSourceKimi: "#C4A7FF", entity.SessionSourceOpenCode: "#E8A85C",
	} {
		brand := brands.forSource(source)
		if brand.Source != source || brand.Name == "" || brand.Mark == "" || seen[brand.Mark] {
			t.Fatalf("invalid or duplicate brand for %q", source)
		}
		seen[brand.Mark] = true
		var svg struct {
			XMLName xml.Name
			ViewBox string `xml:"viewBox,attr"`
		}
		if err := xml.Unmarshal([]byte(strings.TrimSpace(brand.LogoSVG)), &svg); err != nil || svg.XMLName.Local != "svg" || svg.ViewBox == "" {
			t.Fatalf("missing SVG logo for %q: %v", source, err)
		}
		img, err := png.DecodeConfig(bytes.NewReader(brand.LogoPNG))
		if err != nil || max(img.Width, img.Height) != 32 || brand.Color != color {
			t.Fatalf("expected a 32px terminal logo and %s fallback for %q, got %+v and %s: %v", color, source, img, brand.Color, err)
		}
	}
}
