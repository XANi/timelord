package report

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/XANi/timelord/db"
	"github.com/XANi/timelord/normalize"
)

// Query selects what a report covers (doc/reports.md#query).
type Query struct {
	// From and To bound the report: time entries are cut to [From, To).
	From, To time.Time
	// Include keeps the tasks with at least one tag matching one of these
	// patterns. Empty keeps every task, tags or not.
	Include []string
	// Exclude then drops the tasks with any tag matching one of these.
	Exclude []string
	// GroupBy lists the tag prefixes to group tasks by, in order
	// (doc/reports.md#grouping-soft-hierarchy).
	GroupBy []string
	// Days splits time into days: time zone and day end.
	Days db.Days
	// Now is where running time entries end.
	Now time.Time
}

// tagPattern matches tags: a whole tag, or every tag with a prefix when
// written as "prefix:*".
type tagPattern struct {
	norm   string
	prefix bool
}

func parsePatterns(patterns []string) ([]tagPattern, error) {
	out := make([]tagPattern, 0, len(patterns))
	for _, p := range patterns {
		norm, err := normalize.Tag(p)
		if err != nil {
			return nil, err
		}
		if prefix, ok := strings.CutSuffix(norm, ":*"); ok {
			out = append(out, tagPattern{norm: prefix, prefix: true})
		} else {
			out = append(out, tagPattern{norm: norm})
		}
	}
	return out, nil
}

// matchAny reports whether any of the normalized tags matches any pattern.
func matchAny(patterns []tagPattern, tags []string) bool {
	for _, p := range patterns {
		for _, tag := range tags {
			if p.prefix {
				if prefix, _, ok := normalize.SplitTag(tag); ok && prefix == p.norm {
					return true
				}
			} else if tag == p.norm {
				return true
			}
		}
	}
	return false
}

// groupPrefixes normalizes the GroupBy prefixes; "client:" means "client".
func groupPrefixes(prefixes []string) ([]string, error) {
	out := make([]string, 0, len(prefixes))
	for _, p := range prefixes {
		norm := strings.TrimSpace(strings.TrimSuffix(normalize.Name(p), ":"))
		if norm == "" || strings.Contains(norm, ":") {
			return nil, fmt.Errorf("invalid group prefix %q", p)
		}
		out = append(out, norm)
	}
	return out, nil
}

func (q *Query) validate() error {
	if q.From.IsZero() || q.To.IsZero() {
		return errors.New("report needs a start and an end")
	}
	if !q.To.After(q.From) {
		return fmt.Errorf("report end (%s) must be later than its start (%s)",
			q.To.Format("2006-01-02 15:04"), q.From.Format("2006-01-02 15:04"))
	}
	if q.Now.IsZero() {
		q.Now = time.Now()
	}
	if q.Days.Location == nil {
		q.Days.Location = time.Local
	}
	return nil
}
