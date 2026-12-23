package updatecheck

import (
	"context"
	"time"
	_ "time/tzdata" // the image may come without time zones

	"github.com/photonring/marineris-server/internal/store"
)

const (
	// lookEvery is how often Daily looks whether the check is due. It does not
	// wait for the exact time: settings and the system's clock change.
	lookEvery = time.Minute
	// settle is how long a missed check waits after the start, and retryAfter how
	// long a check that failed waits for the next try.
	settle     = 10 * time.Minute
	retryAfter = 10 * time.Minute
)

const timeOfDay = "15:04"

// ValidTime tells whether t is a time of the daily check: "04:00".
func ValidTime(t string) bool {
	_, err := time.Parse(timeOfDay, t)
	return err == nil && len(t) == len(timeOfDay)
}

// ValidZone tells whether name is a time zone of the IANA database; "" is UTC.
func ValidZone(name string) bool {
	_, err := time.LoadLocation(name)
	return err == nil && name != "Local" // the server's: UTC in a container
}

// Daily makes the check that runs by itself every day, at the time of the
// settings, and what follows it.
type Daily struct {
	*Checker
	// Started is when Marineris did.
	Started time.Time
	// Follow is what the daily check starts once it is over, in order: each
	// waits for the one before. "Check now" starts none, and neither does a check
	// during which the daily one was turned off.
	Follow []func(context.Context)

	// retryAt is when a check that failed is tried again.
	retryAt time.Time
}

// Run makes the daily checks until ctx ends.
func (d *Daily) Run(ctx context.Context) {
	t := time.NewTicker(lookEvery)
	defer t.Stop()
	for {
		d.Tick(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick makes the daily check, and what follows it, if it is due at now.
func (d *Daily) Tick(ctx context.Context, now time.Time) {
	due, err := d.due(ctx, now)
	if err != nil {
		if ctx.Err() == nil {
			d.Log.Error("the daily check for Updates cannot tell when it is due", "err", err)
		}
		return
	}
	if !due {
		return
	}
	d.Log.Info("daily check for Updates")
	if d.Check() != nil { // it is in the log
		d.retryAt = now.Add(retryAfter)
		return
	}
	// Before what follows, which can be long: a restart does not begin again.
	if err := d.Store.EndDailyCheck(ctx); err != nil {
		d.Log.Error("the end of the daily check for Updates was not saved", "err", err)
		d.retryAt = now.Add(retryAfter)
		return
	}
	for _, follow := range d.Follow {
		if st, err := d.Store.GetSettings(ctx); err != nil || !st.UpdateCheckEnabled {
			return
		}
		follow(ctx)
	}
}

func (d *Daily) due(ctx context.Context, now time.Time) (bool, error) {
	if now.Before(d.retryAt) {
		return false, nil
	}
	// The settings first: a new time is stored after the mark that goes with it.
	st, err := d.Store.GetSettings(ctx)
	if err != nil || !st.SetupComplete || !st.UpdateCheckEnabled {
		return false, err
	}
	last, err := d.Store.DailyCheck(ctx)
	if err != nil {
		return false, err
	}
	at, err := lastTime(st, now)
	if err != nil {
		return false, err
	}
	// A mark far ahead was left by a clock that was wrong.
	if last != nil && !last.Before(at) && last.Before(now.Add(24*time.Hour)) {
		return false, nil
	}
	missed := at.Before(d.Started)
	return !missed || !now.Before(d.Started.Add(settle)), nil
}

// lastTime is the last time of the daily check that is not after now. Each day
// has one, also when the clocks change: a time that does not exist that day is
// moved by the hour that is missing, and of one that comes twice, one counts.
func lastTime(st store.Settings, now time.Time) (time.Time, error) {
	zone, err := time.LoadLocation(st.UpdateCheckZone)
	if err != nil {
		return time.Time{}, err
	}
	clock, err := time.Parse(timeOfDay, st.UpdateCheckTime)
	if err != nil {
		return time.Time{}, err
	}
	year, month, day := now.In(zone).Date()
	// From tomorrow: a time moved before midnight belongs to the day after.
	for day++; ; day-- {
		if at := time.Date(year, month, day, clock.Hour(), clock.Minute(), 0, 0, zone); !at.After(now) {
			return at, nil
		}
	}
}
