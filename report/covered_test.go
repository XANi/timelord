package report

import (
	"testing"
	"time"

	"github.com/XANi/timelord/db"
	"github.com/stretchr/testify/assert"
)

var t0 = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

func at(h float64) time.Time { return t0.Add(time.Duration(h * float64(time.Hour))) }

func entry(start, end float64) db.TimeEntry {
	e := at(end)
	return db.TimeEntry{Start: at(start), End: &e}
}

func running(start float64) db.TimeEntry { return db.TimeEntry{Start: at(start)} }

func TestCovered(t *testing.T) {
	deleted := entry(20, 30)
	deleted.Deleted = true
	for _, tc := range []struct {
		name    string
		entries []db.TimeEntry
		want    time.Duration
	}{
		{"none", nil, 0},
		{"one", []db.TimeEntry{entry(0, 1.5)}, 90 * time.Minute},
		{"overlap counts once (doc example)", []db.TimeEntry{entry(0, 5), entry(1, 2)}, 5 * time.Hour},
		{"partial overlap", []db.TimeEntry{entry(1, 3), entry(0, 2)}, 3 * time.Hour},
		{"touching", []db.TimeEntry{entry(0, 1), entry(1, 2)}, 2 * time.Hour},
		{"gap", []db.TimeEntry{entry(0, 1), entry(2, 3)}, 2 * time.Hour},
		{"running counts up to now", []db.TimeEntry{entry(0, 1), running(9)}, 2 * time.Hour},
		{"starting in the future", []db.TimeEntry{running(11)}, 0},
		{"end before start", []db.TimeEntry{entry(3, 2)}, 0},
		{"deleted", []db.TimeEntry{deleted}, 0},
	} {
		assert.Equal(t, tc.want, Covered(tc.entries, at(10)), tc.name)
	}
}
