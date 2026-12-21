package timespec

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFormatDuration(t *testing.T) {
	// below a day it is Go's format, cut to whole seconds
	for _, d := range []time.Duration{
		time.Second, 59 * time.Second, time.Minute, 65*time.Minute + 30*time.Second,
		time.Hour, 23*time.Hour + 59*time.Minute + 59*time.Second, -5 * time.Minute,
	} {
		assert.Equal(t, d.String(), FormatDuration(d))
	}
	day := 24 * time.Hour
	for _, tc := range []struct {
		d    time.Duration
		want string
	}{
		{0, "0s"},
		{999 * time.Millisecond, "0s"},
		{90*time.Second + 500*time.Millisecond, "1m30s"},
		{day, "1d0h0m0s"},
		{day + 2*time.Hour + 5*time.Second, "1d2h0m5s"},
		{7*day - time.Second, "6d23h59m59s"},
		{7 * day, "1w0d0h0m0s"},
		{17*day + 4*time.Hour + 5*time.Minute + 6*time.Second, "2w3d4h5m6s"},
		{-(day + 30*time.Minute), "-1d0h30m0s"},
		{-(7*day + time.Second), "-1w0d0h0m1s"},
		{365 * day, "52w1d0h0m0s"},
	} {
		assert.Equal(t, tc.want, FormatDuration(tc.d), tc.d.String())
	}
}

func TestParseDuration(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"0":          0,
		"45s":        45 * time.Second,
		"90m":        90 * time.Minute,
		"1h30m":      90 * time.Minute,
		"1h 30m":     90 * time.Minute,
		" 1.5h ":     90 * time.Minute,
		".5h":        30 * time.Minute,
		"2d":         2 * Day,
		"1.5d":       36 * time.Hour,
		"1w2d3h4m5s": Week + 2*Day + 3*time.Hour + 4*time.Minute + 5*time.Second,
		"-1d0h30m0s": -(Day + 30*time.Minute),
		"+4h":        4 * time.Hour,
		"1h5m30s":    time.Hour + 5*time.Minute + 30*time.Second,
		"1m1s":       61 * time.Second,
		"2h0m0s5s":   2*time.Hour + 5*time.Second, // parts simply add up
	} {
		got, err := ParseDuration(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}
	for _, in := range []string{"", "-", "h", "4", "4x", "5ms", "1h-5m", "1,5h", "ago"} {
		_, err := ParseDuration(in)
		assert.Error(t, err, in)
	}
	// what FormatDuration writes reads back
	for _, d := range []time.Duration{0, time.Second, 65 * time.Minute, 3*Week + Day + 30*time.Second, -2 * Day} {
		got, err := ParseDuration(FormatDuration(d))
		require.NoError(t, err)
		assert.Equal(t, d, got, FormatDuration(d))
	}
}

func TestParseTime(t *testing.T) {
	warsaw, err := time.LoadLocation("Europe/Warsaw")
	require.NoError(t, err)
	now := time.Date(2026, 12, 21, 10, 30, 15, 0, warsaw)
	at := func(day, h, m, s int) time.Time { return time.Date(2026, 12, day, h, m, s, 0, warsaw) }
	for in, want := range map[string]time.Time{
		"now":                       now,
		" NOW ":                     now,
		"4h ago":                    now.Add(-4 * time.Hour),
		"1h30m ago":                 now.Add(-90 * time.Minute),
		"1h 30m  ago":               now.Add(-90 * time.Minute),
		"2d ago":                    now.Add(-48 * time.Hour),
		"0s ago":                    now,
		"9:05":                      at(21, 9, 5, 0),
		"09:05:07":                  at(21, 9, 5, 7),
		"23:00":                     at(21, 23, 0, 0),
		"today 9:05":                at(21, 9, 5, 0),
		"Yesterday 22:00":           at(20, 22, 0, 0),
		"2026-12-01 14:00":          at(1, 14, 0, 0),
		"2026-12-01 14:00:30":       at(1, 14, 0, 30),
		"2026-12-01T14:00":          at(1, 14, 0, 0),
		"2026-12-01  14:00":         at(1, 14, 0, 0),
		"2026-12-01T14:00:00Z":      time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC),
		"2026-12-01T14:00:00+02:00": time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC),
	} {
		got, err := ParseTime(in, now)
		require.NoError(t, err, in)
		assert.True(t, want.Equal(got), "%q: want %s, got %s", in, want, got)
	}
	got, err := ParseTime("2026-12-01 14:00", now)
	require.NoError(t, err)
	assert.Equal(t, warsaw, got.Location(), "in now's time zone")

	for _, in := range []string{"", "yesterday", "tomorrow 10:00", "2026-12-01", "25:00", "-4h ago", "4h", "today 2026-12-01 10:00", "ago"} {
		_, err := ParseTime(in, now)
		assert.Error(t, err, in)
	}
	assert.True(t, IsTimeOfDay(" 9:05 "))
	assert.False(t, IsTimeOfDay("today 9:05"))
}
