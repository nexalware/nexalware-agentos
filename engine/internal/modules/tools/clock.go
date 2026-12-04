package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// buildClock makes clock: the current date, time and time zone, here or in a named zone.
func buildClock(settings json.RawMessage, _ Policy, _ *Session) ([]Tool, error) {
	var s struct{}
	if err := decode(settings, &s); err != nil {
		return nil, err
	}
	return []Tool{{
		Name:        "clock",
		Description: "Gives the current date, time, weekday and time zone. Use it whenever the answer depends on today's date or the time.",
		Parameters: `{"type":"object","properties":{"time_zone":{"type":"string","maxLength":64,` +
			`"description":"An IANA time zone such as Africa/Lagos or America/New_York; leave out for this computer's zone."}},` +
			`"additionalProperties":false}`,
		Run: func(_ context.Context, arguments json.RawMessage) (string, error) {
			var in struct {
				TimeZone string `json:"time_zone"`
			}
			_ = json.Unmarshal(arguments, &in)
			return now(time.Now(), in.TimeZone)
		},
	}}, nil
}

// now describes a moment in a time zone, or in the local zone when zone is empty.
func now(t time.Time, zone string) (string, error) {
	loc := time.Local
	if zone != "" {
		l, err := time.LoadLocation(zone)
		if err != nil {
			return "", fmt.Errorf("unknown time zone %q; use a name such as Africa/Lagos", zone)
		}
		loc = l
	}
	t = t.In(loc)
	name := loc.String()
	if name == "Local" {
		name, _ = t.Zone()
	}
	return result(map[string]string{
		"date":       t.Format("2006-01-02"),
		"time":       t.Format("15:04:05"),
		"weekday":    t.Weekday().String(),
		"time_zone":  name,
		"utc_offset": t.Format("-07:00"),
		"iso":        t.Format(time.RFC3339),
	})
}
