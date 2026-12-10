package menubar

import (
	"testing"

	"yapnesia/internal/domain/entity"
)

func TestSessionRateRowsRankMeasuredSessionsAndScaleTheBars(t *testing.T) {
	a, b, zero := 590000.0, 295000.0, 0.0
	session := func(source entity.SessionSource, title string, rate *float64) entity.SessionUsage {
		return entity.SessionUsage{Session: entity.SessionMetadata{Ref: entity.SessionRef{Source: source, ID: title}, Title: title}, TokensPerHour: rate}
	}
	rows := usageDisplay([]entity.SessionUsage{
		session(entity.SessionSourceKimi, "Not measured", nil),
		session(entity.SessionSourceKimi, "Zero", &zero),
		session(entity.SessionSourceCodex, "Review", &b),
		session(entity.SessionSourceKimi, "Implement\nfeature", &a),
	})
	if len(rows) != 4 || rows[0].number != "590K" || rows[0].title != "Implement feature" || rows[0].fill != 100 ||
		rows[1].number != "295K" || rows[1].fill != 50 || rows[2].number != "0" || rows[2].fill != 0 ||
		rows[3].number != "—" {
		t.Fatalf("rows=%+v", rows)
	}
}

func TestSessionRateRowsGroupNestedSubagentsBeforeRanking(t *testing.T) {
	root := entity.SessionRef{Source: entity.SessionSourceCodex, ID: "main"}
	child := entity.SessionRef{Source: entity.SessionSourceCodex, ID: "child"}
	grandchild := entity.SessionRef{Source: entity.SessionSourceCodex, ID: "grandchild"}
	pending := entity.SessionRef{Source: entity.SessionSourceCodex, ID: "pending"}
	sameIDOtherAgent := entity.SessionRef{Source: entity.SessionSourceKimi, ID: root.ID}
	rate := func(n float64) *float64 { return &n }
	rows := usageDisplay([]entity.SessionUsage{
		{Session: entity.SessionMetadata{Ref: grandchild, ParentRef: child, IsSubagent: true}, TokensPerHour: rate(140000)},
		{Session: entity.SessionMetadata{Ref: pending, ParentRef: root, IsSubagent: true}},
		{Session: entity.SessionMetadata{Ref: sameIDOtherAgent, Title: "Separate task"}, TokensPerHour: rate(300000)},
		{Session: entity.SessionMetadata{Ref: root, Title: "Implement feature"}, TokensPerHour: rate(130000)},
		{Session: entity.SessionMetadata{Ref: child, ParentRef: root, IsSubagent: true}, TokensPerHour: rate(130000)},
	})
	if len(rows) != 2 || rows[0].title != "Implement feature (+3)" || rows[0].number != "≥400K" || rows[0].fill != 100 ||
		rows[1].title != "Separate task" || rows[1].fill != 75 || rows[1].number != "300K" {
		t.Fatalf("rows=%+v", rows)
	}
}

func TestSessionRateRowsKeepGroupsWithIdleParents(t *testing.T) {
	parent := entity.SessionRef{Source: entity.SessionSourceKimi, ID: "idle-parent"}
	rate := 1200.0
	sessions := []entity.SessionUsage{
		{Session: entity.SessionMetadata{Ref: entity.SessionRef{Source: parent.Source, ID: "a"}, ParentRef: parent, IsSubagent: true}, TokensPerHour: &rate},
		{Session: entity.SessionMetadata{Ref: entity.SessionRef{Source: parent.Source, ID: "b"}, ParentRef: parent, IsSubagent: true}, TokensPerHour: &rate},
	}
	rows := usageDisplay(sessions)
	if len(rows) != 1 || rows[0].title != "Session idle-parent (+2)" || rows[0].number != "2K" {
		t.Fatalf("rows=%+v", rows)
	}
	sessions[1].ParentTitle = "Improve the session-browser refresh"
	rows = usageDisplay(sessions)
	if len(rows) != 1 || rows[0].title != "Improve the session-b… (+2)" {
		t.Fatalf("known parent title should keep the descendant count when shortened: %+v", rows)
	}
}

func TestSessionRateRowsDoNotMergeMalformedParentCycles(t *testing.T) {
	first := entity.SessionRef{Source: entity.SessionSourceCodex, ID: "first"}
	second := entity.SessionRef{Source: entity.SessionSourceCodex, ID: "second"}
	rate := 20.0
	rows := usageDisplay([]entity.SessionUsage{
		{Session: entity.SessionMetadata{Ref: first, ParentRef: second, IsSubagent: true}, TokensPerHour: &rate},
		{Session: entity.SessionMetadata{Ref: second, ParentRef: first, IsSubagent: true}, TokensPerHour: &rate},
	})
	if len(rows) != 2 || rows[0].title != "[s] first" || rows[1].title != "[s] second" || rows[0].number != "20" || rows[1].number != "20" {
		t.Fatalf("rows=%+v", rows)
	}
}
