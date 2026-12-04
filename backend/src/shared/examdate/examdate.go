package examdate

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Printed day/month orders. Infer reads a numeric date day first, and month
// first only when day first is not a calendar date.
const (
	DMY   = "DMY"
	MDY   = "MDY"
	DMONY = "DMONY" // day, month abbreviation, year (NIDEK: 28/JAN/2001)
	Infer = ""
)

var (
	// \b: a day/month never starts inside a longer number, so the tail of an
	// ISO date ("2017-08-28" -> "17-08-28") is not read as day-month-year.
	// The month may be printed as a name; OCR reads the O of OCT/OUT as 0.
	datePattern    = regexp.MustCompile(`(?i)\b(\d{1,2})[/.-]([a-z0]{3}|\d{1,2})[/.-](\d{4}|\d{2})\b`)
	isoDatePattern = regexp.MustCompile(`\b(\d{4})-(\d{1,2})-(\d{1,2})\b`)
	timePattern    = regexp.MustCompile(`\b(\d{1,2}):(\d{2})(?::(\d{2}))?`)
)

var monthNumbers = map[string]int{
	"jan": 1, "fev": 2, "feb": 2, "mar": 3, "abr": 4, "apr": 4,
	"mai": 5, "may": 5, "jun": 6, "jul": 7, "ago": 8, "aug": 8,
	"set": 9, "sep": 9, "out": 10, "oct": 10, "nov": 11, "dez": 12, "dec": 12,
}

// Parse finds the first printed date in raw, read in the device's order (DMY,
// MDY or Infer), and returns it as "yyyy-mm-dd", followed by " hh:mm[:ss]"
// when a time is printed beside it. A year-first (ISO) date or a month name
// fixes the order. ok is false when there is no calendar date.
func Parse(raw, order string) (string, bool) {
	if iso := isoDatePattern.FindStringSubmatch(raw); iso != nil {
		raw = strings.Replace(raw, iso[0], iso[3]+"/"+iso[2]+"/"+iso[1], 1)
		order = DMY
	}
	match := datePattern.FindStringSubmatch(raw)
	if match == nil {
		return "", false
	}
	first, _ := strconv.Atoi(match[1])
	year, _ := strconv.Atoi(match[3])
	if len(match[3]) == 2 {
		year += 2000
	}

	date := ""
	if second, err := strconv.Atoi(match[2]); err != nil {
		date = calendarDate(year, monthNumbers[strings.ReplaceAll(strings.ToLower(match[2]), "0", "o")], first)
	} else {
		switch order {
		case DMY:
			date = calendarDate(year, second, first)
		case MDY:
			date = calendarDate(year, first, second)
		case Infer:
			if date = calendarDate(year, second, first); date == "" {
				date = calendarDate(year, first, second)
			}
		}
	}
	if date == "" {
		return "", false
	}

	if t := timePattern.FindStringSubmatch(strings.Replace(raw, match[0], "", 1)); t != nil {
		hour, _ := strconv.Atoi(t[1])
		date += fmt.Sprintf(" %02d:%s", hour, t[2])
		if t[3] != "" {
			date += ":" + t[3]
		}
	}
	return date, true
}

// calendarDate returns "yyyy-mm-dd", or "" when the day does not exist.
func calendarDate(year, month, day int) string {
	date := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	if month < 1 || month > 12 || date.Day() != day {
		return ""
	}
	return date.Format("2006-01-02")
}
