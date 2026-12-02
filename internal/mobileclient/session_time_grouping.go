package mobileclient

import (
	"shioji/internal/app"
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
