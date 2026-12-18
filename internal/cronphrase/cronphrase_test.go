package cronphrase

import "testing"

func TestDescribe(t *testing.T) {
	for cron, want := range map[string]string{
		"15 22 * * *":    "Every day at 22:15",
		"0 11 * * 1-5":   "Weekdays at 11:00",
		"0 9,18 * * 1-5": "Weekdays at 09:00 and 18:00",
		"0 10 * * 6,0":   "Weekends at 10:00",
		"17 13 * * 5":    "Fridays at 13:17",
		"0 8 * * 1":      "Mondays at 08:00",
		"0 18 * * 0":     "Sundays at 18:00",
		"30 21 * * 2,4":  "Tuesdays and Thursdays at 21:30",
		"5 9 1 * *":      "Monthly on day 1 at 09:05",
		"0 9 * * 7":      "Sundays at 09:00",
		"*/15 * * * *":   "cron */15 * * * *",
		"bad":            "cron bad",
	} {
		if got := Describe(cron); got != want {
			t.Errorf("Describe(%q) = %q, want %q", cron, got, want)
		}
	}
}
