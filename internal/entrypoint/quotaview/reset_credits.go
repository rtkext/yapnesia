package quotaview

import (
	"fmt"
	"time"

	"yapnesia/internal/domain/entity"
)

func ResetCreditsLine(credits *entity.QuotaResetCredits, now time.Time) string {
	if credits == nil || (!credits.NextExpiresAt.IsZero() && !credits.NextExpiresAt.After(now)) {
		return ""
	}
	if credits.Available == 1 {
		if credits.NextExpiresAt.IsZero() {
			return "1 reset credit"
		}
		return "1 reset credit · expires " + credits.NextExpiresAt.Local().Format("Jan 02, 15:04")
	}
	line := fmt.Sprintf("%d reset credits", credits.Available)
	if credits.Available > 0 && !credits.NextExpiresAt.IsZero() {
		line += " · next expires " + credits.NextExpiresAt.Local().Format("Jan 02, 15:04")
	}
	return line
}
