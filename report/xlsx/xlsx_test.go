package xlsx

import (
	"bytes"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/XANi/timelord/db"
	"github.com/XANi/timelord/report"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
)

func dec(day int, clock string) time.Time {
	t, err := time.Parse("2006-01-02 15:04", "2026-12-01 "+clock)
	if err != nil {
		panic(err)
	}
	return t.AddDate(0, 0, day-1)
}

func build(t *testing.T) *report.Report {
	d, err := db.New(db.Config{Path: filepath.Join(t.TempDir(), "t.sqlite3")})
	require.NoError(t, err)
	t.Cleanup(func() { _ = d.Close() })
	days := db.Days{Location: time.UTC}
	add := func(name string, tags []string, start, end time.Time) *db.FindResult {
		find, _, err := d.AddTimeEntry(name, tags, start, end, days)
		require.NoError(t, err)
		return find
	}
	add("install", []string{"client:a"}, dec(1, "09:00"), dec(1, "12:00"))
	add("install", []string{"client:a"}, dec(5, "22:00"), dec(6, "01:30")) // Saturday night
	add("call", []string{"client:a"}, dec(1, "11:30"), dec(1, "12:30"))
	add("lawn", nil, dec(2, "10:00"), dec(2, "11:00"))
	add("lawn", nil, dec(2, "10:30"), dec(2, "11:15")) // overlaps its own time entry
	old := add("old", []string{"client:b"}, dec(3, "10:00"), dec(3, "10:45"))
	_, err = d.DeleteTask(old.Task.ID)
	require.NoError(t, err)

	r, err := report.Build(d, report.Query{
		From: dec(1, "00:00"), To: dec(8, "00:00"), Now: dec(7, "12:00"),
		GroupBy: []string{"client"}, Days: days,
	})
	require.NoError(t, err)
	return r
}

func open(t *testing.T, r *report.Report) *excelize.File {
	var buf bytes.Buffer
	require.NoError(t, Write(&buf, r))
	f, err := excelize.OpenReader(&buf)
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func cell(t *testing.T, f *excelize.File, sheet, ref string) string {
	t.Helper()
	v, err := f.GetCellValue(sheet, ref)
	require.NoError(t, err)
	return v
}

func raw(t *testing.T, f *excelize.File, sheet, ref string) string {
	t.Helper()
	v, err := f.GetCellValue(sheet, ref, excelize.Options{RawCellValue: true})
	require.NoError(t, err)
	return v
}

func cellStyle(t *testing.T, f *excelize.File, sheet, ref string) *excelize.Style {
	t.Helper()
	id, err := f.GetCellStyle(sheet, ref)
	require.NoError(t, err)
	st, err := f.GetStyle(id)
	require.NoError(t, err)
	return st
}

func fill(t *testing.T, f *excelize.File, sheet, ref string) string {
	t.Helper()
	st := cellStyle(t, f, sheet, ref)
	if len(st.Fill.Color) == 0 {
		return ""
	}
	return st.Fill.Color[0]
}

// rowOf finds the row whose column A is text, in the first 50 rows.
func rowOf(t *testing.T, f *excelize.File, sheet, text string) int {
	t.Helper()
	rows, err := f.GetRows(sheet)
	require.NoError(t, err)
	for i, row := range rows {
		if len(row) > 0 && row[0] == text {
			return i + 1
		}
	}
	t.Fatalf("no row %q in %s", text, sheet)
	return 0
}

func ref(col string, row int) string {
	return col + strconv.Itoa(row)
}

func TestWriteTotals(t *testing.T) {
	f := open(t, build(t))
	assert.Equal(t, []string{SheetByDay, SheetTotals, SheetDays, SheetEntries}, f.GetSheetList())

	const s = SheetTotals
	assert.Equal(t, "2026-12-01 to 2026-12-07", cell(t, f, s, "B2"))
	assert.Equal(t, "all tasks", cell(t, f, s, "B3"))
	assert.Equal(t, "client", cell(t, f, s, "B4"))

	header := rowOf(t, f, s, "Task")
	assert.Equal(t, []string{"Task", "Tags", "Time", "Hours", "Deleted", "Deleted hours"}, mustRow(t, f, s, header))
	assert.Equal(t, colorHeaderFill, fill(t, f, s, ref("A", header)))

	a := rowOf(t, f, s, "client:a")
	assert.Equal(t, "7:00", cell(t, f, s, ref("C", a)), "install 3h + 3h30m, the call's half hour outside it")
	assert.Equal(t, "7.00", cell(t, f, s, ref("D", a)))
	days, err := strconv.ParseFloat(raw(t, f, s, ref("C", a)), 64)
	require.NoError(t, err)
	assert.InDelta(t, 7.0/24, days, 1e-9, "a duration is a fraction of a day")
	assert.Equal(t, groupFills[0], fill(t, f, s, ref("A", a)))
	assert.True(t, cellStyle(t, f, s, ref("A", a)).Font.Bold)

	install := rowOf(t, f, s, "install")
	assert.Equal(t, "6:30", cell(t, f, s, ref("C", install)))
	assert.Equal(t, "", fill(t, f, s, ref("A", install)), "overlapping another task does not count")
	assert.Equal(t, colorOverlap, fill(t, f, s, ref("A", rowOf(t, f, s, "lawn"))), "overlaps its own time entry")
	assert.Equal(t, 1, cellStyle(t, f, s, ref("A", install)).Alignment.Indent)

	old := rowOf(t, f, s, "old (deleted)")
	assert.Equal(t, "", cell(t, f, s, ref("C", old)))
	assert.Equal(t, "0:45", cell(t, f, s, ref("E", old)))
	assert.True(t, cellStyle(t, f, s, ref("A", old)).Font.Italic)

	assert.Equal(t, "(no client)", cell(t, f, s, ref("A", rowOf(t, f, s, "(no client)"))))
	total := rowOf(t, f, s, "Total")
	assert.Equal(t, "8:15", cell(t, f, s, ref("C", total)))
	assert.Equal(t, "0:45", cell(t, f, s, ref("E", total)))

	panes, err := f.GetPanes(s)
	require.NoError(t, err)
	assert.True(t, panes.Freeze)
	assert.Equal(t, header, panes.YSplit)
}

func mustRow(t *testing.T, f *excelize.File, sheet string, row int) []string {
	rows, err := f.GetRows(sheet)
	require.NoError(t, err)
	return rows[row-1]
}

func TestWriteDays(t *testing.T) {
	f := open(t, build(t))
	const s = SheetDays
	assert.Equal(t, []string{"Task", "Tags", "12-01", "12-02", "12-03", "12-04", "12-05", "12-06", "12-07", "Total"}, mustRow(t, f, s, 1))
	assert.Equal(t, "Tue", cell(t, f, s, "C2"))
	install := rowOf(t, f, s, "install")
	assert.Equal(t, "3:00", cell(t, f, s, ref("C", install)))
	assert.Equal(t, "", cell(t, f, s, ref("D", install)))
	assert.Equal(t, "2:00", cell(t, f, s, ref("G", install)), "Saturday 22:00 to midnight")
	assert.Equal(t, "1:30", cell(t, f, s, ref("H", install)), "Sunday after midnight")
	assert.Equal(t, colorWeekend, fill(t, f, s, ref("G", install)))
	assert.Equal(t, "6:30", cell(t, f, s, ref("J", install)))
	total := rowOf(t, f, s, "Total")
	assert.Equal(t, "3:30", cell(t, f, s, ref("C", total)), "09:00 to 12:30, the overlap once")
	assert.Equal(t, "8:15", cell(t, f, s, ref("J", total)))
	assert.Equal(t, "0:45", cell(t, f, s, ref("E", rowOf(t, f, s, "Deleted tasks"))))
}

func TestWriteEntries(t *testing.T) {
	f := open(t, build(t))
	const s = SheetEntries
	assert.Equal(t, []string{"Day", "Start", "End", "Duration", "Hours", "Task", "Tags", "Annotation", "Notes"}, mustRow(t, f, s, 1))
	assert.Equal(t, []string{"2026-12-01", "2026-12-01 09:00", "2026-12-01 12:00", "3:00", "3.00", "install", "client:a"},
		mustRow(t, f, s, 2))
	assert.Equal(t, "", fill(t, f, s, "F2"))
	assert.Equal(t, "overlaps other time entries of the task for 30m0s", mustRow(t, f, s, 4)[8])
	assert.Equal(t, colorOverlap, fill(t, f, s, "F4"))
	assert.Equal(t, "2026-12-01 11:30", cell(t, f, s, "B3"))
	assert.Equal(t, "46357.4791666667", raw(t, f, s, "B3"), "rounded, not cut to just below 11:30")
	assert.Equal(t, "task deleted", mustRow(t, f, s, 6)[8])
	assert.Equal(t, "2026-12-05", cell(t, f, s, "A7"), "the day it started")
}

func TestWriteWithoutDeleted(t *testing.T) {
	r := build(t)
	var kept []*report.Task
	for _, task := range r.Tasks {
		if !task.Info.Deleted {
			kept = append(kept, task)
		}
	}
	r.Tasks = kept
	r.Root = &report.Group{Tasks: kept, Times: report.Times{Time: r.Root.Time}}
	f := open(t, r)
	for _, sheet := range []string{SheetByDay, SheetTotals} {
		header := rowOf(t, f, sheet, "Task")
		assert.Equal(t, []string{"Task", "Tags", "Time", "Hours"}, mustRow(t, f, sheet, header), "%s: no deleted columns", sheet)
	}
}

func TestWriteByDay(t *testing.T) {
	f := open(t, build(t))
	const s = SheetByDay
	assert.Equal(t, "2026-12-01 to 2026-12-07", cell(t, f, s, "B2"))
	header := rowOf(t, f, s, "Task")
	rows, err := f.GetRows(s)
	require.NoError(t, err)
	var names []string
	for _, row := range rows[header : len(rows)-3] {
		names = append(names, row[0])
	}
	assert.Equal(t, []string{
		"2026-12-01 Tue", "client:a", "call", "install",
		"2026-12-02 Wed", "(no client)", "lawn",
		"2026-12-03 Thu", "client:b", "old (deleted)",
		"2026-12-05 Sat", "client:a", "install",
		"2026-12-06 Sun", "client:a", "install",
		"Total",
	}, names)

	first := header + 1
	assert.Equal(t, "3:30", cell(t, f, s, ref("C", first)), "09:00 to 12:30")
	assert.Equal(t, colorDay, fill(t, f, s, ref("A", first)))
	assert.Equal(t, groupFills[1], fill(t, f, s, ref("A", first+1)))
	assert.Equal(t, 2, cellStyle(t, f, s, ref("A", first+2)).Alignment.Indent, "tasks under the day and the group")
	assert.Equal(t, "2:00", cell(t, f, s, ref("C", rowOf(t, f, s, "2026-12-05 Sat"))), "22:00 to midnight")
	assert.Equal(t, "8:15", cell(t, f, s, ref("C", rowOf(t, f, s, "Total"))))
}
