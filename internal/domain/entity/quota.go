package entity

import "time"

type QuotaSource string

const (
	QuotaOAuth      QuotaSource = "OAuth"
	QuotaAppServer  QuotaSource = "App Server"
	QuotaSessionLog QuotaSource = "JSONL"
)

type QuotaWindow struct {
	Duration         time.Duration
	RemainingPercent *float64
	ResetsAt         time.Time
}

type QuotaSnapshot struct {
	FiveHour, Weekly *QuotaWindow
	ObservedAt       time.Time
	Source           QuotaSource
}

func (s QuotaSnapshot) Available() bool { return s.FiveHour != nil || s.Weekly != nil }
