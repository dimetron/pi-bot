// Package cronphrase turns the 5-field cron expressions kagent schedules use
// into short English ("Weekdays at 11:00"). Anything it does not recognise is
// returned as "cron <expr>", never guessed.
package cronphrase

import (
	"fmt"
	"strconv"
	"strings"
)

var dayNames = []string{"Sundays", "Mondays", "Tuesdays", "Wednesdays", "Thursdays", "Fridays", "Saturdays"}

// Describe returns a phrase for cron, or "cron <cron>" when it is not a
// fixed-time daily, weekly or monthly schedule.
func Describe(cron string) string {
	raw := "cron " + strings.TrimSpace(cron)
	f := strings.Fields(cron)
	if len(f) != 5 || f[3] != "*" {
		return raw
	}
	minute, err := strconv.Atoi(f[0])
	if err != nil || minute < 0 || minute > 59 {
		return raw
	}
	var times []string
	for _, h := range strings.Split(f[1], ",") {
		hour, err := strconv.Atoi(h)
		if err != nil || hour < 0 || hour > 23 {
			return raw
		}
		times = append(times, fmt.Sprintf("%02d:%02d", hour, minute))
	}
	at := "at " + join(times)

	dom, dow := f[2], f[4]
	switch {
	case dom != "*" && dow == "*":
		day, err := strconv.Atoi(dom)
		if err != nil || day < 1 || day > 31 {
			return raw
		}
		return fmt.Sprintf("Monthly on day %d %s", day, at)
	case dom != "*":
		return raw
	}
	days, ok := weekdays(dow)
	if !ok {
		return raw
	}
	return days + " " + at
}

// weekdays names a day-of-week field: *, 1-5, 6,0 or a list of days.
func weekdays(dow string) (string, bool) {
	switch dow {
	case "*":
		return "Every day", true
	case "1-5", "MON-FRI":
		return "Weekdays", true
	case "6,0", "0,6", "6-7", "SAT,SUN":
		return "Weekends", true
	}
	var names []string
	for _, d := range strings.Split(dow, ",") {
		n, err := strconv.Atoi(d)
		if err != nil || n < 0 || n > 7 {
			return "", false
		}
		names = append(names, dayNames[n%7])
	}
	return join(names), true
}

func join(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}
