package entity

type TokenUsageKey struct {
	Agent   SessionSource
	Model   string
	Project string
}

type TokenUsage struct {
	Total          int64
	CacheableInput int64 // Input from records with known cache accounting.
	CachedInput    int64
}

func (u *TokenUsage) Add(other TokenUsage) {
	u.Total += other.Total
	u.CacheableInput += other.CacheableInput
	u.CachedInput += other.CachedInput
}

type TokenUsageTotals map[TokenUsageKey]TokenUsage

func (t TokenUsageTotals) Add(key TokenUsageKey, other TokenUsage) {
	usage := t[key]
	usage.Add(other)
	t[key] = usage
}

func (t TokenUsageTotals) Merge(other TokenUsageTotals) {
	for key, usage := range other {
		t.Add(key, usage)
	}
}
