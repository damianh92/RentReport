package period

import (
	"testing"
	"time"
)

func date(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 12, 0, 0, 0, time.UTC)
}

func TestFor(t *testing.T) {
	tests := []struct {
		name        string
		now         time.Time
		rolloverDay int
		want        string
	}{
		{"start of month stays", date(2026, time.September, 1), 28, "2026-09"},
		{"day before rollover stays", date(2026, time.September, 27), 28, "2026-09"},
		{"rollover day advances", date(2026, time.September, 28), 28, "2026-10"},
		{"after rollover advances", date(2026, time.September, 30), 28, "2026-10"},
		{"december rolls into next year", date(2026, time.December, 29), 28, "2027-01"},
		{"february 28 advances", date(2026, time.February, 28), 28, "2026-03"},
		{"leap february 28 advances", date(2028, time.February, 28), 28, "2028-03"},
		{"custom threshold", date(2026, time.September, 25), 25, "2026-10"},
		{"custom threshold not reached", date(2026, time.September, 24), 25, "2026-09"},
		{"threshold clamped to short month", date(2026, time.April, 30), 31, "2026-05"},
		{"threshold clamped in february", date(2026, time.February, 28), 31, "2026-03"},
		{"out of range threshold falls back to first", date(2026, time.September, 1), 0, "2026-10"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := For(tc.now, tc.rolloverDay).String(); got != tc.want {
				t.Errorf("For(%s, %d) = %s, want %s", tc.now.Format(time.DateOnly), tc.rolloverDay, got, tc.want)
			}
		})
	}
}

func TestForRespectsLocation(t *testing.T) {
	buenosAires, err := time.LoadLocation("America/Argentina/Buenos_Aires")
	if err != nil {
		t.Skipf("time zone data unavailable: %v", err)
	}

	// 28 September 00:30 UTC is still 27 September locally, so the receipt
	// belongs to September and not October.
	utcInstant := time.Date(2026, time.September, 28, 0, 30, 0, 0, time.UTC)

	if got := For(utcInstant, 28).String(); got != "2026-10" {
		t.Errorf("UTC instant = %s, want 2026-10", got)
	}
	if got := For(utcInstant.In(buenosAires), 28).String(); got != "2026-09" {
		t.Errorf("Buenos Aires instant = %s, want 2026-09", got)
	}
}

func TestNextPrevious(t *testing.T) {
	december := Period{Year: 2026, Month: time.December}
	if got := december.Next().String(); got != "2027-01" {
		t.Errorf("Next() = %s, want 2027-01", got)
	}

	january := Period{Year: 2026, Month: time.January}
	if got := january.Previous().String(); got != "2025-12" {
		t.Errorf("Previous() = %s, want 2025-12", got)
	}
}

func TestParse(t *testing.T) {
	valid := map[string]string{
		"2026-09":  "2026-09",
		"2026-1":   "2026-01",
		" 2026-12": "2026-12",
	}
	for input, want := range valid {
		got, err := Parse(input)
		if err != nil {
			t.Errorf("Parse(%q) returned error: %v", input, err)
			continue
		}
		if got.String() != want {
			t.Errorf("Parse(%q) = %s, want %s", input, got, want)
		}
	}

	invalid := []string{"", "2026", "2026-13", "2026-00", "abcd-09", "2026-ab", "1800-05"}
	for _, input := range invalid {
		if _, err := Parse(input); err == nil {
			t.Errorf("Parse(%q) should have failed", input)
		}
	}
}

func TestFormat(t *testing.T) {
	p := Period{Year: 2026, Month: time.September}

	tests := []struct {
		template string
		locale   string
		want     string
	}{
		{"{YYYY}-{MM} - Rent", "en", "2026-09 - Rent"},
		{"Rent receipt for {MONTH} {YYYY}", "en", "Rent receipt for September 2026"},
		{"Comprobante de {MONTH} {YYYY}", "es", "Comprobante de septiembre 2026"},
		{"{YY}/{M}/{MON}", "en", "26/9/Sep"},
		{"unknown locale falls back {MONTH}", "de", "unknown locale falls back September"},
		{"no placeholders", "en", "no placeholders"},
		{"unknown {PLACEHOLDER} kept", "en", "unknown {PLACEHOLDER} kept"},
	}

	for _, tc := range tests {
		if got := p.Format(tc.template, tc.locale); got != tc.want {
			t.Errorf("Format(%q, %q) = %q, want %q", tc.template, tc.locale, got, tc.want)
		}
	}
}
