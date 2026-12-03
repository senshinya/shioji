package mobileclient

import (
	"shioji/internal/app"
	"shioji/internal/domain"
	"time"
)

type SessionInputDay = app.SessionInputDay

const (
	SessionInputToday     = app.SessionInputToday
	SessionInputYesterday = app.SessionInputYesterday
	SessionInputEarlier   = app.SessionInputEarlier
	SessionInputUnknown   = app.SessionInputUnknown
)

func StartOfDay(now time.Time) time.Time {
	return app.StartOfDay(now)
}

func InputDay(stamp, now time.Time) SessionInputDay {
	return app.InputDay(stamp, now)
}

func SessionUpdatedAt(s domain.Session, inputTimes map[string]time.Time) time.Time {
	return app.SessionUpdatedAt(s, inputTimes)
}
