package tui

import (
	"fmt"
	"slices"
	"strings"
	"yapnesia/internal/domain/entity"
)

type sessionListRow struct {
	index, depth, childCount int
	expanded                 bool
}

func groupRows(items []item, expanded map[entity.SessionRef]bool, ranks []int) []sessionListRow {
	byRef := make(map[entity.SessionRef]int, len(items))
	for i, item := range items {
		byRef[item.ref] = i
	}
	parents := make([]int, len(items))
	order := make([]int, len(items))
	for i, item := range items {
		parents[i], order[i] = -1, i
		if parent, ok := byRef[item.parentRef]; ok && parent != i &&
			item.parentRef.ID != "" && item.parentRef.Source == item.ref.Source {
			parents[i] = parent
		}
	}
	var revealed []bool
	if len(ranks) != 0 {
		revealed = make([]bool, len(items))
		for i, rank := range ranks {
			if rank == 0 {
				continue
			}
			for parent := parents[i]; parent >= 0; parent = parents[parent] {
				if revealed[parent] && ranks[parent] >= rank {
					break
				}
				revealed[parent] = true
				ranks[parent] = max(ranks[parent], rank)
			}
		}
		slices.SortStableFunc(order, func(a, b int) int { return ranks[b] - ranks[a] })
	}
	children := make([][]int, len(items))
	for _, i := range order {
		if parent := parents[i]; parent >= 0 {
			children[parent] = append(children[parent], i)
		}
	}

	type pending struct {
		index, depth int
		visible      bool
	}
	rows := make([]sessionListRow, 0, len(items))
	visited := make([]bool, len(items))
	var stack []pending
	for _, i := range order {
		if parents[i] >= 0 {
			continue
		}
		stack = append(stack, pending{index: i, visible: true})
		for len(stack) != 0 {
			last := len(stack) - 1
			node := stack[last]
			stack = stack[:last]
			visited[node.index] = true
			branch := children[node.index]
			open := expanded[items[node.index].ref] || (revealed != nil && revealed[node.index])
			if node.visible {
				rows = append(rows, sessionListRow{node.index, node.depth, len(branch), open})
			}
			// Visit folded descendants too, to distinguish them from rootless cycles.
			showChildren := node.visible && open
			for j := len(branch) - 1; j >= 0; j-- {
				stack = append(stack, pending{branch[j], node.depth + 1, showChildren})
			}
		}
	}
	for _, i := range order {
		if !visited[i] {
			rows = append(rows, sessionListRow{index: i})
		}
	}
	return rows
}

func (m *model) rebuildRows(selected entity.SessionRef) bool {
	m.rows = groupRows(m.items, m.expandedGroups, m.searchRanks())
	if m.agentFilter != "" {
		m.rows = slices.DeleteFunc(m.rows, func(row sessionListRow) bool {
			return !strings.EqualFold(string(m.items[row.index].ref.Source), m.agentFilter)
		})
	}
	m.selected = 0
	for i, row := range m.rows {
		if m.items[row.index].ref == selected {
			m.selected = i
			return true
		}
	}
	return false
}

func (m *model) selectedItem() *item {
	return &m.items[m.rows[m.selected].index]
}

func (m *model) toggleSelectedGroup() {
	if len(m.rows) == 0 || m.rows[m.selected].childCount == 0 {
		return
	}
	ref := m.selectedItem().ref
	if m.expandedGroups[ref] {
		delete(m.expandedGroups, ref)
	} else {
		if m.expandedGroups == nil {
			m.expandedGroups = make(map[entity.SessionRef]bool)
		}
		m.expandedGroups[ref] = true
	}
	m.listTop = 0
	m.rebuildRows(ref)
	m.updateStatus()
}

func (r sessionListRow) decorateTitle(title string, width int) (string, string) {
	indent := strings.Repeat("  ", min(r.depth, width/4))
	if r.childCount == 0 {
		return indent + title, ""
	}
	marker := "▸"
	if r.expanded {
		marker = "▾"
	}
	return fmt.Sprintf("%s%s %s (%d)", indent, marker, title, r.childCount), marker
}
