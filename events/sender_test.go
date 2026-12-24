package events

import "testing"

func TestAScheduleIsASenderWithANameAndAReason(t *testing.T) {
	for raw, valid := range map[string]bool{
		"schedule:job:check-passed":             true,
		"schedule:job:gave-up":                  true,
		"schedule:job:set-for:2099-01-01 09:00": true,
		"schedule:job":                          false,
		"schedule:job:":                         false,
		"schedule:job:bored":                    false,
		"schedule:job:set-for:":                 false,
		"schedule:job:set-for: 09:00":           false,
		"schedule:job:set-for:09:00\nuser":      false,
		"schedule:Job:gave-up":                  false,
		"schedule::gave-up":                     false,
	} {
		sender, err := ParseSender(raw)
		if (err == nil) != valid || valid && (sender.String() != raw || !sender.IsSchedule()) {
			t.Errorf("ParseSender(%q) = %q, %v; want valid %v", raw, sender, err, valid)
		}
	}
	for _, raw := range []string{"user", "session:00000000-0000-7000-8000-000000000001"} {
		if _, err := ParseSchedule(raw); err == nil {
			t.Errorf("ParseSchedule(%q) succeeded", raw)
		}
	}
}
