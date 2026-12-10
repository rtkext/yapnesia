package entity

import "strings"

// CompareSessionMetadata orders sessions by latest modification, breaking ties by ID.
func CompareSessionMetadata(a, b SessionMetadata) int {
	if order := b.ModifiedAt.Compare(a.ModifiedAt); order != 0 {
		return order
	}
	return strings.Compare(a.Ref.ID, b.Ref.ID)
}
