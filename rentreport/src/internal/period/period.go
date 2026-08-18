// Package period resolves which rent period a receipt belongs to and renders
// it into file names and message captions.
package period

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Period is a rent month: the month the payment covers, which is not
// necessarily the month the receipt was uploaded in.
type Period struct {
	Year  int
	Month time.Month
}

// For resolves the period a receipt uploaded at now belongs to.
//
// Rent is often paid a few days in advance, so once the local date reaches
// rolloverDay the receipt is assumed to cover the following month. The
// threshold is clamped to the length of the current month, so a rolloverDay of
// 31 still triggers on 28 February.
func For(now time.Time, rolloverDay int) Period {
	if rolloverDay < 1 {
		rolloverDay = 1
	}
	if rolloverDay > 31 {
		rolloverDay = 31
	}

	threshold := min(rolloverDay, daysIn(now.Year(), now.Month()))

	p := Period{Year: now.Year(), Month: now.Month()}
	if now.Day() >= threshold {
		p = p.Next()
	}
	return p
}

// Next returns the following period.
func (p Period) Next() Period {
	if p.Month == time.December {
		return Period{Year: p.Year + 1, Month: time.January}
	}
	return Period{Year: p.Year, Month: p.Month + 1}
}

// Previous returns the preceding period.
func (p Period) Previous() Period {
	if p.Month == time.January {
		return Period{Year: p.Year - 1, Month: time.December}
	}
	return Period{Year: p.Year, Month: p.Month - 1}
}

// String renders the canonical "2026-09" form used as a stable identifier.
func (p Period) String() string {
	return fmt.Sprintf("%04d-%02d", p.Year, int(p.Month))
}

// Parse reads the canonical "2026-09" form.
func Parse(s string) (Period, error) {
	year, month, ok := strings.Cut(strings.TrimSpace(s), "-")
	if !ok {
		return Period{}, fmt.Errorf("invalid period %q, expected YYYY-MM", s)
	}

	y, err := strconv.Atoi(year)
	if err != nil || y < 1970 || y > 9999 {
		return Period{}, fmt.Errorf("invalid year in period %q", s)
	}

	m, err := strconv.Atoi(month)
	if err != nil || m < 1 || m > 12 {
		return Period{}, fmt.Errorf("invalid month in period %q", s)
	}

	return Period{Year: y, Month: time.Month(m)}, nil
}

// Format expands the placeholders supported in filename_template and
// whatsapp_caption. Unknown placeholders are left untouched.
//
//	{YYYY}  2026      {MM}     09
//	{YY}    26        {M}      9
//	{MONTH} September  {MON}   Sep
func (p Period) Format(template, locale string) string {
	names := monthNames(locale)
	full := names.full[p.Month-1]
	short := names.short[p.Month-1]

	return strings.NewReplacer(
		"{YYYY}", strconv.Itoa(p.Year),
		"{YY}", fmt.Sprintf("%02d", p.Year%100),
		"{MM}", fmt.Sprintf("%02d", int(p.Month)),
		"{M}", strconv.Itoa(int(p.Month)),
		"{MONTH}", full,
		"{MON}", short,
	).Replace(template)
}

type nameSet struct {
	full  [12]string
	short [12]string
}

var localeNames = map[string]nameSet{
	"en": {
		full:  [12]string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"},
		short: [12]string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"},
	},
	"es": {
		full:  [12]string{"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"},
		short: [12]string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"},
	},
}

func monthNames(locale string) nameSet {
	if names, ok := localeNames[strings.ToLower(locale)]; ok {
		return names
	}
	return localeNames["en"]
}

// daysIn returns the number of days in the given month.
func daysIn(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}
