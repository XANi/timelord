package db

import (
	"path/filepath"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zaptest"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type tLogger struct{ t *testing.T }

func (l *tLogger) Printf(s string, args ...any) { l.t.Logf(s, args...) }

// captureRecorder keeps every op, including ops of rolled-back transactions.
type captureRecorder struct{ ops []Op }

func (c *captureRecorder) RecordOp(_ *gorm.DB, op Op) error {
	c.ops = append(c.ops, op)
	return nil
}

func (c *captureRecorder) entities() []string {
	var e []string
	for _, op := range c.ops {
		e = append(e, op.Entity)
	}
	return e
}

func openTestDB(t *testing.T, path string, rec OpRecorder) (*DB, error) {
	return New(Config{
		Path:       path,
		Logger:     zaptest.NewLogger(t).Sugar(),
		Recorder:   rec,
		GormLogger: logger.New(&tLogger{t}, logger.Config{LogLevel: logger.Warn, IgnoreRecordNotFoundError: true}),
	})
}

func newTestDB(t *testing.T) (*DB, *captureRecorder) {
	rec := &captureRecorder{}
	d, err := openTestDB(t, filepath.Join(t.TempDir(), "t.sqlite3"), rec)
	require.NoError(t, err)
	t.Cleanup(func() { _ = d.Close() })
	return d, rec
}

var t0 = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

func hours(h float64) time.Time { return t0.Add(time.Duration(h * float64(time.Hour))) }

func TestInstanceID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.sqlite3")
	d, err := openTestDB(t, path, nil)
	require.NoError(t, err)
	id := d.InstanceID()
	assert.Regexp(t, regexp.MustCompile(`^[a-z0-9.-]+-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`), id)
	require.NoError(t, d.Close())

	d, err = openTestDB(t, path, nil)
	require.NoError(t, err)
	assert.Equal(t, id, d.InstanceID(), "instance ID is kept across opens")
	require.NoError(t, d.setMeta(metaSchemaVersion, "99"))
	require.NoError(t, d.Close())

	_, err = openTestDB(t, path, nil)
	assert.ErrorContains(t, err, "newer than this program supports")
}

func TestSanitizeHostname(t *testing.T) {
	assert.Equal(t, "my-laptop.local", sanitizeHostname("My_Laptop.local"))
	assert.Equal(t, "host", sanitizeHostname(""))
	assert.Equal(t, "host", sanitizeHostname("__"))
	assert.Len(t, sanitizeHostname(string(make([]byte, 100))+"a"), 1)
}

func TestOpsRecorded(t *testing.T) {
	d, rec := newTestDB(t)
	_, _, err := d.Start("fix printer", []string{"client:a"}, t0)
	require.NoError(t, err)
	assert.Equal(t, []string{EntityTask, EntityTag, EntityTaskTag, EntityTimeEntry}, rec.entities())
	for _, op := range rec.ops {
		assert.NotContains(t, op.Fields, "identity_key", "local-only fields are not synced")
		assert.NotContains(t, op.Fields, "normalized_name", "local-only fields are not synced")
		assert.NotEmpty(t, op.ID)
	}

	rec.ops = nil
	_, _, err = d.Start("other", nil, hours(1))
	require.NoError(t, err)
	assert.Equal(t, []string{EntityTask, EntityTimeEntry, EntityTimeEntry}, rec.entities(),
		"new task, stopped time entry, new time entry")
	assert.Equal(t, map[string]any{"end_at": hours(1)}, rec.ops[1].Fields, "updates carry only changed fields")
}

func TestDays(t *testing.T) {
	warsaw, err := time.LoadLocation("Europe/Warsaw")
	require.NoError(t, err)
	utc := func(s string) time.Time {
		v, err := time.Parse("2006-01-02 15:04", s)
		require.NoError(t, err)
		return v
	}
	six := TimeOfDay{Hour: 6}
	for _, tc := range []struct {
		days Days
		at   string
		want string
	}{
		{Days{Location: time.UTC}, "2026-12-20 00:00", "2026-12-20"},
		{Days{Location: time.UTC}, "2026-12-20 23:59", "2026-12-20"},
		{Days{Location: time.UTC, End: six}, "2026-12-20 05:59", "2026-12-19"},
		{Days{Location: time.UTC, End: six}, "2026-12-20 06:00", "2026-12-20"},
		{Days{Location: time.UTC, End: six}, "2027-01-01 05:00", "2026-12-31"},
		{Days{Location: warsaw}, "2026-12-20 23:30", "2026-12-21"},
		// Warsaw is UTC+1 in December
		{Days{Location: warsaw, End: TimeOfDay{Hour: 6, Minute: 30}}, "2026-12-21 05:20", "2026-12-20"},
		{Days{Location: warsaw, End: TimeOfDay{Hour: 6, Minute: 30}}, "2026-12-21 05:30", "2026-12-21"},
	} {
		assert.Equal(t, tc.want, tc.days.Of(utc(tc.at)).String(), "%s with %+v", tc.at, tc.days)
	}

	days := Days{Location: time.UTC}
	assert.Equal(t, "2026-12-20", days.Range(utc("2026-12-20 22:00"), utc("2026-12-21 00:00")).String(),
		"ending at midnight has no time on the next day")
	assert.Equal(t, "2026-12-20 to 2026-12-21", days.Range(utc("2026-12-20 22:00"), utc("2026-12-21 00:01")).String())
	assert.Equal(t, "2026-12-21", days.Range(utc("2026-12-21 00:00"), utc("2026-12-21 00:00")).String())
	assert.Equal(t, "2026-12-20 to 2026-12-21", days.Range(utc("2026-12-21 10:00"), utc("2026-12-20 10:00")).String(),
		"an end before the start")

	r := DayRange{First: Date{2026, 12, 1}, Last: Date{2026, 12, 5}}
	assert.True(t, r.Overlaps(DayRange{First: Date{2026, 12, 5}, Last: Date{2026, 12, 9}}))
	assert.True(t, r.Overlaps(DayRange{First: Date{2026, 11, 1}, Last: Date{2026, 12, 1}}))
	assert.True(t, r.Overlaps(DayRange{First: Date{2026, 12, 2}, Last: Date{2026, 12, 3}}))
	assert.False(t, r.Overlaps(DayRange{First: Date{2026, 12, 6}, Last: Date{2026, 12, 6}}))
	assert.False(t, r.Overlaps(DayRange{First: Date{2026, 11, 1}, Last: Date{2026, 11, 30}}))
}

func TestTypes(t *testing.T) {
	_, err := ParseStatus("new")
	assert.Error(t, err)
	_, err = ParseStatus("bogus")
	assert.Error(t, err)
	_, err = ParseDate("2026-13-01")
	assert.Error(t, err)
	_, err = ParseTimeOfDay("25:00")
	assert.Error(t, err)

	d, err := ParseDate("2026-12-01")
	require.NoError(t, err)
	assert.False(t, d.Reached(time.Date(2026, 11, 30, 23, 59, 59, 0, time.Local)))
	assert.True(t, d.Reached(time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)))
	assert.True(t, d.Reached(time.Date(2027, 1, 1, 0, 0, 0, 0, time.Local)))
}

func ids(tasks []*TaskInfo) []string {
	var out []string
	for _, t := range tasks {
		out = append(out, t.ID)
	}
	slices.Sort(out)
	return out
}
