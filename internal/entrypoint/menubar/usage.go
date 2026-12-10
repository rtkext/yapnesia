package menubar

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"yapnesia/internal/domain/entity"
)

const maxSessionGroups = 5

type sessionRateRow struct {
	source        entity.SessionSource
	title, number string
	fill          float64
}

type sessionRateGroup struct {
	root               entity.SessionRef
	title              string
	latest             time.Time
	rate               float64 // Negative when no member has a measurement.
	subagents          int
	standaloneSubagent bool
	partial            bool
}

func usageRoot(item entity.SessionUsage, byRef map[entity.SessionRef]entity.SessionUsage) (entity.SessionRef, string, bool) {
	current := item
	for range len(byRef) {
		meta := current.Session
		parent := meta.ParentRef
		if parent.ID == "" || parent == meta.Ref || parent.Source != meta.Ref.Source {
			return meta.Ref, meta.Title, meta.IsSubagent
		}
		next, ok := byRef[parent]
		if !ok {
			return parent, current.ParentTitle, false
		}
		current = next
	}
	// Malformed cycles have no trustworthy root.
	return item.Session.Ref, item.Session.Title, item.Session.IsSubagent
}

func usageDisplay(sessions []entity.SessionUsage) []sessionRateRow {
	byRef := make(map[entity.SessionRef]entity.SessionUsage, len(sessions))
	for _, s := range sessions {
		byRef[s.Session.Ref] = s
	}
	byRoot := make(map[entity.SessionRef]*sessionRateGroup)
	var groups []*sessionRateGroup
	for _, s := range sessions {
		root, title, subagent := usageRoot(s, byRef)
		group := byRoot[root]
		if group == nil {
			group = &sessionRateGroup{root: root, rate: -1, standaloneSubagent: subagent}
			byRoot[root] = group
			groups = append(groups, group)
		}
		if group.title == "" {
			group.title = title
		}
		if root != s.Session.Ref {
			group.subagents++
		}
		if s.Session.ModifiedAt.After(group.latest) {
			group.latest = s.Session.ModifiedAt
		}
		if s.TokensPerHour != nil {
			rate := *s.TokensPerHour
			group.rate = max(group.rate, 0) + rate
		} else {
			group.partial = true
		}
	}
	slices.SortFunc(groups, func(a, b *sessionRateGroup) int {
		return cmp.Or(cmp.Compare(b.rate, a.rate), b.latest.Compare(a.latest), cmp.Compare(a.root.Source, b.root.Source),
			cmp.Compare(a.root.ID, b.root.ID))
	})
	groups = groups[:min(len(groups), maxSessionGroups)]
	rows := make([]sessionRateRow, 0, len(groups))
	if len(groups) == 0 {
		return rows
	}
	peak := groups[0].rate
	for _, g := range groups {
		row := sessionRateRow{source: g.root.Source, title: groupTitle(g), number: "—"}
		if g.rate >= 0 {
			row.number = formatRate(g.rate)
			if g.partial {
				row.number = "≥" + row.number
			}
			if peak > 0 {
				row.fill = 100 * g.rate / peak
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func groupTitle(g *sessionRateGroup) string {
	clean := func(s string) string {
		return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }), " ")
	}
	title := clean(g.title)
	id := clean(g.root.ID)
	suffix := ""
	if g.subagents > 0 {
		title = cmp.Or(title, strings.TrimSpace("Session "+id))
		suffix = fmt.Sprintf(" (+%d)", g.subagents)
	} else {
		title = cmp.Or(title, id, "Session")
		if g.standaloneSubagent {
			title = "[s] " + title
		}
	}
	width := 27 - len(suffix)
	if r := []rune(title); len(r) > width {
		title = string(r[:width-1]) + "…"
	}
	return title + suffix
}

func formatRate(n float64) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.1fB", n/1_000_000_000)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", n/1_000_000)
	case n >= 1000:
		return fmt.Sprintf("%.0fK", n/1000)
	default:
		return fmt.Sprintf("%.0f", n)
	}
}
