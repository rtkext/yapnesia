package entity

// SessionRelation explains why a session is near the selected session.
type SessionRelation int

const (
	RelatedParent SessionRelation = iota + 1
	RelatedChild
	RelatedProject
)

type RelatedSession struct {
	Metadata SessionMetadata
	Scope    SessionIndexScope
	Relation SessionRelation
}
