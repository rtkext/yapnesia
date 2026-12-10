package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/settings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

var catalogViewport = tea.WindowSizeMsg{Width: 120, Height: 30}

func largeCatalog(size int) []entity.SessionMetadata {
	rows := make([]entity.SessionMetadata, size)
	start := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	longTitle := strings.Repeat(" · 修正 · cafe\u0301", 8)
	for i := range rows {
		id := fmt.Sprintf("session-%06d", i+1)
		rows[i] = row(id)
		rows[i].Title = "会話 " + id + longTitle
		rows[i].ModifiedAt = start.Add(-time.Duration(i) * time.Minute)
	}
	return rows
}

func largeCatalogModel(tb testing.TB, rows []entity.SessionMetadata) *model {
	tb.Setenv("HOME", tb.TempDir())
	m := newModel(tb.Context(), RunOptions{
		SessionSources: []entity.SessionSource{entity.SessionSourceCodex},
		Settings:       usecases.NewSettingsUseCase(settings.Repository{}),
		Index: testSessionIndex{catalog: func(limit int) ([]entity.SessionMetadata, error) {
			if limit > 0 {
				return rows[:min(limit, len(rows))], nil
			}
			return rows, nil
		}},
	})
	m.Update(catalogViewport)
	return m
}

func TestLargeCatalogNavigationAndResize(t *testing.T) {
	const size = 100_000
	m := largeCatalogModel(t, largeCatalog(size))
	deliver(t, m, deliver(t, m, m.Init()))

	check := func(viewport tea.WindowSizeMsg, first, selected int) {
		t.Helper()
		view := m.View().Content
		if !utf8.ValidString(view) {
			t.Fatal("frame contains invalid UTF-8")
		}
		lines := strings.Split(view, "\n")
		if len(lines) != viewport.Height {
			t.Fatalf("frame has %d lines, want %d", len(lines), viewport.Height)
		}
		for i, line := range lines {
			if width := ansi.StringWidth(line); width > viewport.Width {
				t.Fatalf("line %d is %d cells wide (viewport %d): %q", i, width, viewport.Width, ansi.Strip(line))
			}
		}
		for i, line := range lines[1 : len(lines)-1] {
			number := first + i
			plain := ansi.Strip(line)
			title := fmt.Sprintf("会話 session-%06d", number)
			if !strings.Contains(plain, title) || strings.HasPrefix(plain, ">") != (number == selected) {
				t.Fatalf("row %d does not show %q (selected=%t): %q", i, title, number == selected, plain)
			}
		}
		if status := ansi.Strip(lines[len(lines)-1]); !strings.Contains(status, fmt.Sprintf("%d/%d", selected, size)) {
			t.Fatalf("status does not report selection %d/%d: %q", selected, size, status)
		}
	}

	check(catalogViewport, 1, 1)
	m.Update(tea.KeyPressMsg{Code: 'G', Text: "G"})
	check(catalogViewport, size-catalogViewport.Height+3, size)
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	small := tea.WindowSizeMsg{Width: 72, Height: 9}
	m.Update(small)
	check(small, size-small.Height+3, size-1)
	g := tea.KeyPressMsg{Code: 'g', Text: "g"}
	m.Update(g)
	m.Update(g)
	check(small, 1, 1)
}

func BenchmarkLargeCatalog(b *testing.B) {
	for _, size := range []int{1_000, 10_000, 100_000} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			base := largeCatalogModel(b, largeCatalog(size))
			loaded := base.loadIndexedCatalog(0)()
			b.Run("ApplyCatalog", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					m := *base
					m.Update(loaded)
				}
			})

			base.Update(loaded)
			base.Update(tea.KeyPressMsg{Code: 'G', Text: "G"})
			keys := [...]tea.KeyPressMsg{{Code: tea.KeyUp}, {Code: tea.KeyDown}}
			// Start outside the bottom clamp so each key also scrolls the viewport.
			for range catalogViewport.Height {
				base.Update(keys[0])
			}
			b.Run("View", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					base.View()
				}
			})
			b.Run("NavigateAndView", func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; b.Loop(); i++ {
					base.Update(keys[i%len(keys)])
					base.View()
				}
			})
		})
	}
}
