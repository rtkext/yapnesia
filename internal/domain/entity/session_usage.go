package entity

type SessionUsage struct {
	Session       SessionMetadata
	ParentTitle   string   // Optional title for an inactive parent identified by Session.ParentRef.
	TokensPerHour *float64 // Nil until the journal provides a measurement.
}
