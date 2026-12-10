package quotaview

import (
	"context"
	"fmt"
	"math"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

type OpenRouterReading struct {
	kind  entity.OpenRouterKeyKind
	last  *entity.OpenRouterFunds
	stale bool
}

func (r OpenRouterReading) Refresh(ctx context.Context, reader ports.OpenRouterFundsRepository) OpenRouterReading {
	if reader == nil || reader.Kind() == entity.OpenRouterKeyNone {
		return OpenRouterReading{}
	}
	kind := reader.Kind()
	if kind != r.kind {
		r = OpenRouterReading{kind: kind}
	}
	funds, err := reader.Read(ctx)
	if err != nil {
		r.stale = true
		return r
	}
	return OpenRouterReading{kind: kind, last: &funds}
}

func (r OpenRouterReading) Line() string {
	return OpenRouterLine(r.kind, r.last, r.stale)
}

func OpenRouterLine(kind entity.OpenRouterKeyKind, value *entity.OpenRouterFunds, stale bool) string {
	label := "OpenRouter key budget: "
	account := kind == entity.OpenRouterManagementKey
	if account {
		label = "OpenRouter account balance: "
	}
	if value == nil {
		if stale {
			return label + "inactive"
		}
		return ""
	}
	line := label + "no limit configured"
	if remaining := value.RemainingUSD; remaining != nil {
		sign := ""
		if *remaining < 0 {
			sign = "-"
		}
		line = fmt.Sprintf("%s%s$%.2f", label, sign, math.Abs(*remaining))
		if !account {
			line += " left"
			if value.ResetPeriod != "" {
				line += " · " + value.ResetPeriod + " reset"
			}
		}
	} else if account {
		return label + "inactive"
	}
	if stale {
		line += " · last reading"
	}
	return line
}
