// Package xlsx writes a report as an Excel workbook (doc/reports.md#xlsx).
package xlsx

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/XANi/timelord/db"
	"github.com/XANi/timelord/report"
	"github.com/XANi/timelord/timespec"
	"github.com/xuri/excelize/v2"
)

// Sheet names.
const (
	SheetByDay   = "By day"
	SheetTotals  = "Totals"
	SheetDays    = "Days"
	SheetEntries = "Time entries"
)

// Number formats. Durations are stored as fractions of a day, as Excel does,
// so they can be summed; [h] keeps counting hours past 24.
const (
	fmtDuration = "[h]:mm"
	fmtHours    = "0.00"
	fmtDate     = "yyyy-mm-dd"
	fmtDateTime = "yyyy-mm-dd hh:mm"
)

// Colors, as RGB hex.
const (
	colorHeaderFill = "305496"
	colorHeaderFont = "FFFFFF"
	colorOverlap    = "FCE4D6"
	colorWeekend    = "F2F2F2"
	colorDeleted    = "808080"
	colorDay        = "B4C6E7"
)

// groupFills are the fills of group rows by level, the last one repeating.
var groupFills = []string{"D9E1F2", "E9EEF8", "F4F6FB"}

// Write writes the report as an xlsx workbook.
func Write(out io.Writer, r *report.Report) error {
	f := excelize.NewFile()
	defer f.Close()
	w := &writer{f: f, r: r, styles: map[style]int{}}
	if err := f.SetSheetName("Sheet1", SheetByDay); err != nil {
		return err
	}
	for _, name := range []string{SheetTotals, SheetDays, SheetEntries} {
		if _, err := f.NewSheet(name); err != nil {
			return err
		}
	}
	w.summary(SheetByDay, true)
	w.summary(SheetTotals, false)
	w.days()
	w.entries()
	if w.err != nil {
		return w.err
	}
	if err := f.SetDocProps(&excelize.DocProperties{Title: "timelord report", Creator: "timelord"}); err != nil {
		return err
	}
	return f.Write(out)
}

type writer struct {
	f      *excelize.File
	r      *report.Report
	styles map[style]int
	// err is the first error; writing goes on but does nothing after it.
	err error
}

// style is a cell style; each distinct one becomes one excelize style.
type style struct {
	format       string
	bold, italic bool
	size         float64
	color, fill  string
	indent       int
	topBorder    bool
}

func (w *writer) styleID(st style) int {
	if id, ok := w.styles[st]; ok {
		return id
	}
	es := &excelize.Style{Font: &excelize.Font{Bold: st.bold, Italic: st.italic, Size: st.size, Color: st.color}}
	if st.format != "" {
		es.CustomNumFmt = &st.format
	}
	if st.fill != "" {
		es.Fill = excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{st.fill}}
	}
	if st.indent > 0 {
		// an indent needs an explicit horizontal alignment
		es.Alignment = &excelize.Alignment{Horizontal: "left", Indent: st.indent}
	}
	if st.topBorder {
		es.Border = []excelize.Border{{Type: "top", Color: "000000", Style: 1}}
	}
	id, err := w.f.NewStyle(es)
	if err != nil && w.err == nil {
		w.err = err
	}
	w.styles[st] = id
	return id
}

// set writes a value with a style; col and row count from 1. Values are
// converted: durations to fractions of a day, times and dates to Excel's
// serial numbers in the report's time zone.
func (w *writer) set(sheet string, col, row int, v any, st style) {
	if w.err != nil {
		return
	}
	cell, err := excelize.CoordinatesToCellName(col, row)
	if err != nil {
		w.err = err
		return
	}
	switch x := v.(type) {
	case time.Duration:
		v = days(x)
	case time.Time:
		v = serial(x.In(w.r.Query.Days.Location))
	case db.Date:
		v = serial(time.Date(x.Year, x.Month, x.Day, 0, 0, 0, 0, time.UTC))
	}
	switch x := v.(type) {
	case nil:
	case float64:
		// With its default precision excelize cuts numbers to 15 digits
		// instead of rounding them, which puts 11:30 just below it, shown
		// as 11:29. Ten decimals of a day are well below a millisecond.
		err = w.f.SetCellFloat(sheet, cell, x, 10, 64)
	default:
		err = w.f.SetCellValue(sheet, cell, v)
	}
	if err != nil {
		w.err = err
		return
	}
	if st != (style{}) {
		if err := w.f.SetCellStyle(sheet, cell, cell, w.styleID(st)); err != nil {
			w.err = err
		}
	}
}

// serial is Excel's number for the wall-clock time of t: days since
// 1899-12-30.
func serial(t time.Time) float64 {
	wall := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
	return days(wall.Sub(time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)))
}

// days converts whole seconds to days in a single division, so that the
// result is the closest number to the exact one. Several roundings can land
// just below a minute, which "hh:mm" then shows as the minute before.
func days(d time.Duration) float64 {
	return float64(d/time.Second) / (24 * 60 * 60)
}

func (w *writer) widths(sheet string, widths ...float64) {
	for i, width := range widths {
		if w.err != nil {
			return
		}
		col, err := excelize.ColumnNumberToName(i + 1)
		if err != nil {
			w.err = err
			return
		}
		if err := w.f.SetColWidth(sheet, col, col, width); err != nil {
			w.err = err
		}
	}
}

// freeze keeps the rows above row and the columns left of col in view.
func (w *writer) freeze(sheet string, col, row int) {
	if w.err != nil {
		return
	}
	cell, err := excelize.CoordinatesToCellName(col, row)
	if err != nil {
		w.err = err
		return
	}
	pane := "bottomLeft"
	if col > 1 {
		pane = "bottomRight"
	}
	w.err = w.f.SetPanes(sheet, &excelize.Panes{Freeze: true, XSplit: col - 1, YSplit: row - 1, TopLeftCell: cell, ActivePane: pane})
}

func (w *writer) header(sheet string, row int, titles ...string) {
	st := style{bold: true, color: colorHeaderFont, fill: colorHeaderFill}
	for i, t := range titles {
		w.set(sheet, i+1, row, t, st)
	}
}

// --- By day and Totals ---

// summary writes the query and a table of times: day by day, each day
// followed by its groups and tasks, or the whole report's groups and tasks.
func (w *writer) summary(sheet string, byDay bool) {
	r := w.r
	q := r.Query
	w.set(sheet, 1, 1, "Time report", style{bold: true, size: 14})
	row := 2
	info := func(label, value string) {
		w.set(sheet, 1, row, label, style{bold: true})
		w.set(sheet, 2, row, value, style{})
		row++
	}
	info("Period", period(r))
	if len(q.Include) > 0 {
		info("Tags", strings.Join(q.Include, ", "))
	} else {
		info("Tags", "all tasks")
	}
	if len(q.Exclude) > 0 {
		info("Excluding", strings.Join(q.Exclude, ", "))
	}
	if len(q.GroupBy) > 0 {
		info("Grouped by", strings.Join(q.GroupBy, ", "))
	}
	if q.Days.End != (db.TimeOfDay{}) {
		info("Day end", q.Days.End.String())
	}
	info("Time zone", zoneName(q.Days.Location, q.Now))
	info("Created", q.Now.In(q.Days.Location).Format("2006-01-02 15:04"))
	row++

	deleted := r.HasDeleted()
	titles := []string{"Task", "Tags", "Time", "Hours"}
	if deleted {
		titles = append(titles, "Deleted", "Deleted hours")
	}
	w.header(sheet, row, titles...)
	w.freeze(sheet, 1, row+1)
	row++
	if byDay {
		for _, day := range r.Daily {
			name := day.Date.String() + " " + weekday(day.Date).String()[:3]
			w.summaryTimes(sheet, row, 0, name, "", day.Root.Times, deleted, style{bold: true, fill: colorDay}, len(titles))
			row++
			w.summaryGroup(sheet, day.Root, 1, &row, len(titles))
		}
	} else {
		w.summaryGroup(sheet, r.Root, 0, &row, len(titles))
	}
	w.summaryTimes(sheet, row, 0, "Total", "", r.Root.Times, deleted, style{bold: true, topBorder: true}, len(titles))
	row += 2

	if hasOverlap(r) {
		w.set(sheet, 1, row, "Highlighted tasks have time entries that overlap each other; see "+SheetEntries+".",
			style{fill: colorOverlap})
		row++
	}
	if deleted {
		w.set(sheet, 1, row, "Deleted tasks are in grey; their time is not part of Time.", style{italic: true, color: colorDeleted})
	}
	widths := []float64{45, 30, 10, 10}
	if deleted {
		widths = append(widths, 10, 13)
	}
	w.widths(sheet, widths...)
}

func (w *writer) summaryGroup(sheet string, g *report.Group, level int, row *int, cols int) {
	deleted := w.r.HasDeleted()
	for _, sub := range g.Groups {
		fill := groupFills[min(level, len(groupFills)-1)]
		w.summaryTimes(sheet, *row, level, sub.Name(), "", sub.Times, deleted, style{bold: true, fill: fill}, cols)
		*row++
		w.summaryGroup(sheet, sub, level+1, row, cols)
	}
	for _, t := range g.Tasks {
		st := style{}
		name := t.Info.Name
		if t.Info.Deleted {
			st.italic, st.color = true, colorDeleted
			name += " (deleted)"
		}
		if t.Overlap {
			st.fill = colorOverlap
		}
		w.summaryTimes(sheet, *row, level, name, strings.Join(t.Info.TagNames(), ", "), t.Times, deleted, st, cols)
		*row++
	}
}

// summaryTimes writes one row of a summary table. The name is indented by
// level; st applies to every cell of the row.
func (w *writer) summaryTimes(sheet string, row, level int, name, tags string, times report.Times, deleted bool, st style, cols int) {
	nameStyle := st
	nameStyle.indent = level
	w.set(sheet, 1, row, name, nameStyle)
	w.set(sheet, 2, row, tags, st)
	values := []any{times.Time, times.Time.Hours()}
	if times.Time == 0 && times.Deleted > 0 {
		values = []any{nil, nil} // only deleted time: left empty
	}
	if deleted {
		if times.Deleted > 0 {
			values = append(values, times.Deleted, times.Deleted.Hours())
		} else {
			values = append(values, nil, nil) // left empty
		}
	}
	for i, v := range values {
		cst := st
		cst.format = fmtDuration
		if i%2 == 1 {
			cst.format = fmtHours
		}
		w.set(sheet, 3+i, row, v, cst)
	}
	for col := 3 + len(values); col <= cols; col++ {
		w.set(sheet, col, row, nil, st)
	}
}

// period describes the report's bounds: as days when they fall on day
// starts, otherwise as times.
func period(r *report.Report) string {
	q := r.Query
	first, last := r.Days[0], r.Days[len(r.Days)-1]
	if q.From.Equal(q.Days.Start(first)) && q.To.Equal(q.Days.Start(last.AddDays(1))) {
		if first == last {
			return first.String()
		}
		return first.String() + " to " + last.String()
	}
	const layout = "2006-01-02 15:04"
	return q.From.In(q.Days.Location).Format(layout) + " to " + q.To.In(q.Days.Location).Format(layout)
}

// zoneName names the time zone; the machine's own one by its abbreviation
// and offset, as its name is just "Local".
func zoneName(loc *time.Location, now time.Time) string {
	if loc == time.Local {
		return now.In(loc).Format("MST, UTC-07:00") + " (this machine's)"
	}
	return loc.String()
}

func hasOverlap(r *report.Report) bool {
	for _, t := range r.Tasks {
		if t.Overlap {
			return true
		}
	}
	return false
}

// --- Days ---

func (w *writer) days() {
	const sheet = SheetDays
	r := w.r
	w.set(sheet, 1, 1, "Task", style{bold: true, color: colorHeaderFont, fill: colorHeaderFill})
	w.set(sheet, 2, 1, "Tags", style{bold: true, color: colorHeaderFont, fill: colorHeaderFill})
	w.set(sheet, 1, 2, nil, style{fill: colorHeaderFill})
	w.set(sheet, 2, 2, nil, style{fill: colorHeaderFill})
	totalCol := 3 + len(r.Days)
	for i, day := range r.Days {
		st := style{bold: true, color: colorHeaderFont, fill: colorHeaderFill}
		w.set(sheet, 3+i, 1, fmt.Sprintf("%02d-%02d", day.Month, day.Day), st)
		w.set(sheet, 3+i, 2, weekday(day).String()[:3], st)
	}
	w.set(sheet, totalCol, 1, "Total", style{bold: true, color: colorHeaderFont, fill: colorHeaderFill})
	w.set(sheet, totalCol, 2, nil, style{fill: colorHeaderFill})
	w.freeze(sheet, 3, 3)

	row := 3
	for _, t := range r.Tasks {
		st := style{}
		name := t.Info.Name
		if t.Info.Deleted {
			st.italic, st.color = true, colorDeleted
			name += " (deleted)"
		}
		w.set(sheet, 1, row, name, st)
		w.set(sheet, 2, row, strings.Join(t.Info.TagNames(), ", "), st)
		for i, day := range r.Days {
			w.dayCell(row, 3+i, day, t.ByDay[day], st)
		}
		total := st
		total.format, total.bold = fmtDuration, true
		w.set(sheet, totalCol, row, t.Time+t.Deleted, total)
		row++
	}
	totals := func(label string, pick func(report.Times) time.Duration, st style) {
		st.topBorder = true
		w.set(sheet, 1, row, label, st)
		w.set(sheet, 2, row, nil, st)
		for i, day := range r.Days {
			w.dayCell(row, 3+i, day, pick(r.ByDay[day]), st)
		}
		total := st
		total.format = fmtDuration
		w.set(sheet, totalCol, row, pick(r.Root.Times), total)
		row++
	}
	totals("Total", func(t report.Times) time.Duration { return t.Time }, style{bold: true})
	if r.HasDeleted() {
		totals("Deleted tasks", func(t report.Times) time.Duration { return t.Deleted },
			style{italic: true, color: colorDeleted})
	}
	widths := []float64{35, 25}
	for range r.Days {
		widths = append(widths, 7)
	}
	w.widths(sheet, append(widths, 9)...)
}

// dayCell writes one day's time; empty when there is none. Weekends are
// shaded.
func (w *writer) dayCell(row, col int, day db.Date, d time.Duration, st style) {
	st.format = fmtDuration
	if wd := weekday(day); wd == time.Saturday || wd == time.Sunday {
		st.fill = colorWeekend
	}
	var v any
	if d > 0 {
		v = d
	}
	w.set(SheetDays, col, row, v, st)
}

func weekday(d db.Date) time.Weekday {
	return time.Date(d.Year, d.Month, d.Day, 12, 0, 0, 0, time.UTC).Weekday()
}

// --- Time entries ---

func (w *writer) entries() {
	const sheet = SheetEntries
	r := w.r
	w.header(sheet, 1, "Day", "Start", "End", "Duration", "Hours", "Task", "Tags", "Annotation", "Notes")
	w.freeze(sheet, 1, 2)
	row := 2
	for _, e := range r.Entries {
		st := style{}
		var notes []string
		if e.Running {
			notes = append(notes, "running")
		}
		if e.Cut {
			notes = append(notes, "cut to the report period")
		}
		if e.Overlap > 0 {
			st.fill = colorOverlap
			notes = append(notes, "overlaps other time entries of the task for "+timespec.FormatDuration(e.Overlap))
		}
		if e.Task.Info.Deleted {
			st.italic, st.color = true, colorDeleted
			notes = append(notes, "task deleted")
		}
		with := func(format string) style { s := st; s.format = format; return s }
		w.set(sheet, 1, row, r.Query.Days.Of(e.Start), with(fmtDate))
		w.set(sheet, 2, row, e.Start, with(fmtDateTime))
		w.set(sheet, 3, row, e.End, with(fmtDateTime))
		w.set(sheet, 4, row, e.Duration(), with(fmtDuration))
		w.set(sheet, 5, row, e.Duration().Hours(), with(fmtHours))
		w.set(sheet, 6, row, e.Task.Info.Name, st)
		w.set(sheet, 7, row, strings.Join(e.Task.Info.TagNames(), ", "), st)
		w.set(sheet, 8, row, e.Annotation, st)
		w.set(sheet, 9, row, strings.Join(notes, "; "), st)
		row++
	}
	if w.err == nil && row > 2 {
		w.err = w.f.AutoFilter(sheet, fmt.Sprintf("A1:I%d", row-1), nil)
	}
	w.widths(sheet, 11, 16, 16, 9, 7, 35, 25, 40, 40)
}
