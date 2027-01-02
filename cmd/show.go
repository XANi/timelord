package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"text/template"
	"time"

	"github.com/XANi/timelord/db"
	"github.com/XANi/timelord/report"
	"github.com/urfave/cli/v3"
)

// defaultShowTemplate is used when neither --template nor show_template
// in the config is set.
const defaultShowTemplate = `{{if not .Current}}no task is being tracked
{{end}}{{with .Last}}{{if not .Running}}last: {{end}}{{.Name}}{{with .Tags}} [{{join . ", "}}]{{end}} {{.EntryAlias}}
started {{clock .Start}}{{if .TaskStart.Before .Start}} [first: {{clock .TaskStart}}]{{end}}, {{if .Running}}running{{else}}stopped {{clock .End}}{{end}}, total {{dur .Total}}, current {{dur .Duration}}{{end}}`

const showHelp = `Prints what is being tracked with a Go text/template
(https://pkg.go.dev/text/template), taken from --template, then show_template
in the config file, then the default below. A newline is added if the output
does not end with one.

Data:
  .Current          the running time entry; empty when no task is being tracked
  .Last             the time entry that ran most recently: .Current while
                    tracking, otherwise the one that ended last; empty if
                    there are no time entries at all
  Use {{with .Current}}...{{else}}...{{end}}, as {{.Current.Name}} fails
  when nothing is being tracked.

Fields of .Current and .Last:
  .Name .Tags .Comment .Status .Deleted .Deadline .TaskID   the task
  .EntryID .Annotation                                      the time entry
  .Alias            the task's alias, "@3", for start @3
  .EntryAlias       the time entry's alias, "@3-2", for delete @3-2
  .Start .End       time.Time in local time; .End is zero while running
  .TaskStart        time.Time the task's first time entry started; the same
                    as .Start for the task's first time entry
  .Running          true while running
  .Duration         time.Duration this time entry ran, up to now
  .Total            time.Duration of all the task's time entries, overlaps
                    counted once
  Durations are whole seconds.

Functions:
  dur .Duration         Go duration with days and weeks: "1h5m0s", "2d3h0m0s"
  clock .Start          "15:04" today, "2006-01-02 15:04" on other days
  dayfmt .Start "15:04" "Mon 2 Jan 15:04"
                        the first layout today, the second on other days
  isToday .Start        true on today's date: {{if isToday .Start}}...{{end}}
  join .Tags ", "       strings.Join
  int .Duration.Hours   whole number, cut toward zero like Go's int()
  add sub mul div mod   arithmetic: add 1 2, mod (int .Duration.Minutes) 60;
                        integers give integers (div truncates), a decimal
                        gives a decimal, durations stay durations:
                        dur (sub .Total .Duration)

Own formats, with the methods of Go's time.Time and time.Duration:
  .Start.Format "Mon 2 Jan 15:04"   layout written as the reference time
                                    Mon Jan 2 15:04:05 MST 2006
  .Start.UTC.Format "15:04"         in UTC instead of local time
  .Start.Unix                       seconds since 1970
  .Duration                         Go's own format, no days or weeks
  printf "%.2f" .Total.Hours        decimal hours
  .Duration.Round 60e9              rounded to minutes (argument in ns)
  printf "%02d:%02d" (int .Duration.Hours) (mod (int .Duration.Minutes) 60)
                                    hours and minutes: "01:05"

Status line example:
  {{with .Current}}{{.Name}} {{dur .Duration}}{{else}}idle{{end}}

Default template:
` + defaultShowTemplate

// showData is what the show template is executed with; doc/cli.md#show
// describes it for users.
type showData struct {
	// Current is the running time entry, nil when none is running.
	Current *showEntry
	// Last is Current while tracking, otherwise the time entry that ended
	// last; nil when there are no time entries.
	Last *showEntry
}

// showEntry is a time entry with its task.
type showEntry struct {
	Name     string
	Tags     []string
	Comment  string
	Status   string
	Deleted  bool
	Deadline *db.Date
	TaskID   string
	// Alias is the task's alias, "@3".
	Alias string

	EntryID string
	// EntryAlias is the time entry's alias, "@3-2".
	EntryAlias string
	Annotation string
	// Start and End are in the local time zone; End is zero while running.
	Start   time.Time
	End     time.Time
	Running bool
	// TaskStart is when the task's first time entry started.
	TaskStart time.Time
	// Duration is how long this time entry ran, up to now while running.
	Duration time.Duration
	// Total is the covered time of all the task's time entries.
	Total time.Duration
}

func init() {
	register(showCommand)
}

func showCommand(app *App) *cli.Command {
	return &cli.Command{
		Name:        "show",
		Usage:       "show what is being tracked, or what was tracked last",
		Description: showHelp,
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:  "template",
				Usage: "Go template to print with; overrides show_template from config",
			},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			return app.show(out(c), c.String("template"))
		},
	}
}

// show prints what is being tracked with the template text, or with
// show_template or the default when it is empty. It is also what timelord
// does without a command.
func (app *App) show(w io.Writer, text string) error {
	// whole seconds, like stored times, so durations are too
	now := app.Now().Truncate(time.Second)
	tpl, err := showTemplate(app, text, now)
	if err != nil {
		return err
	}
	d, err := app.openDB(false)
	if err != nil {
		return err
	}
	defer d.Close()
	data, err := newShowData(d, now)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if err := tpl.Execute(&buf, data); err != nil {
		return fmt.Errorf("show template: %w", err)
	}
	if !bytes.HasSuffix(buf.Bytes(), []byte("\n")) {
		buf.WriteByte('\n')
	}
	_, err = w.Write(buf.Bytes())
	return err
}

// showTemplate parses the template from --template, then show_template
// from the config, then the default. Empty values count as unset.
func showTemplate(app *App, flag string, now time.Time) (*template.Template, error) {
	text := defaultShowTemplate
	if flag != "" {
		text = flag
	} else if app.Config.ShowTemplate != "" {
		text = app.Config.ShowTemplate
	}
	tpl, err := template.New("show").Funcs(templateFuncs(now)).Parse(text)
	if err != nil {
		return nil, fmt.Errorf("invalid show template: %w", err)
	}
	return tpl, nil
}

// newShowData uses the last time entry, which is the latest started running
// one while anything runs. Should several run at once, Current is that one.
func newShowData(d *db.DB, now time.Time) (*showData, error) {
	last, err := d.LastTimeEntry()
	if errors.Is(err, db.ErrNotFound) {
		return &showData{}, nil
	}
	if err != nil {
		return nil, err
	}
	entry, err := newShowEntry(d, last, now)
	if err != nil {
		return nil, err
	}
	data := &showData{Last: entry}
	if entry.Running {
		data.Current = entry
	}
	return data, nil
}

func newShowEntry(d *db.DB, e *db.TimeEntry, now time.Time) (*showEntry, error) {
	task, err := d.GetTask(e.TaskID)
	if err != nil {
		return nil, err
	}
	entries, err := d.ListTimeEntries(db.TimeEntryFilter{TaskID: task.ID})
	if err != nil {
		return nil, err
	}
	al, err := d.EntryAliases([]db.TimeEntry{*e}, now)
	if err != nil {
		return nil, err
	}
	s := &showEntry{
		Alias:      db.Alias{Task: al[e.ID].Task}.String(),
		EntryAlias: al[e.ID].String(),
		Name:       task.Name,
		Tags:       task.TagNames(),
		Comment:    task.Comment,
		Status:     string(task.DisplayStatus()),
		Deleted:    task.Deleted,
		Deadline:   task.Deadline,
		TaskID:     task.ID,
		EntryID:    e.ID,
		Annotation: e.Annotation,
		Start:      e.Start.In(now.Location()),
		TaskStart:  e.Start.In(now.Location()),
		Running:    e.End == nil,
		Duration:   entryDuration(e, now),
		Total:      report.Covered(entries, now),
	}
	if e.End != nil {
		s.End = e.End.In(now.Location())
	}
	// entries are ordered by start
	if len(entries) > 0 && entries[0].Start.Before(e.Start) {
		s.TaskStart = entries[0].Start.In(now.Location())
	}
	return s, nil
}
