package entity

type OpenRouterKeyKind uint8

const (
	OpenRouterKeyNone OpenRouterKeyKind = iota
	OpenRouterAPIKey
	OpenRouterManagementKey
)

type OpenRouterFunds struct {
	RemainingUSD *float64 // Nil on success means an uncapped API key.
	ResetPeriod  string   // Only API-key budgets can have a reset period.
}
