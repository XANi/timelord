// Package normalize implements the normalization of task names and tags
// described in doc/data-model.md#normalization.
//
// It is the only implementation: storage, sync, input matching and grouping
// all use it. FixTagTypos is the interface-only typo correction and must be
// called only on what the user typed, never on stored or imported data.
package normalize

import (
	"fmt"
	"strings"

	"golang.org/x/text/cases"
)

// InvalidTagError is returned for tags that cannot be stored.
type InvalidTagError struct {
	Tag    string
	Reason string
}

func (e *InvalidTagError) Error() string {
	return fmt.Sprintf("invalid tag %q: %s", e.Tag, e.Reason)
}

// clean trims s and collapses inner whitespace runs to a single space.
func clean(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// fold applies Unicode case folding. A Caser is not safe for concurrent use,
// so a new one is made per call.
func fold(s string) string {
	return cases.Fold().String(s)
}

// DisplayName returns the spelling of a task name to store: trimmed, inner
// whitespace collapsed, case kept.
func DisplayName(name string) string {
	return clean(name)
}

// Name returns the normalized form of a task name.
func Name(name string) string {
	return fold(clean(name))
}

// DisplayTag returns the spelling of a tag to store: cleaned like a name and
// with the whitespace around the first ':' removed, case kept. Tags with an
// empty prefix or value are rejected.
func DisplayTag(tag string) (string, error) {
	s := clean(tag)
	if s == "" {
		return "", &InvalidTagError{Tag: tag, Reason: "empty tag"}
	}
	prefix, value, ok := strings.Cut(s, ":")
	if !ok {
		return s, nil
	}
	prefix = strings.TrimSpace(prefix)
	value = strings.TrimSpace(value)
	if prefix == "" {
		return "", &InvalidTagError{Tag: tag, Reason: "empty prefix"}
	}
	if value == "" {
		return "", &InvalidTagError{Tag: tag, Reason: "empty value"}
	}
	return prefix + ":" + value, nil
}

// Tag returns the normalized form of a tag.
func Tag(tag string) (string, error) {
	s, err := DisplayTag(tag)
	if err != nil {
		return "", err
	}
	return fold(s), nil
}

// SplitTag splits a tag into prefix and value at the first ':'. hasPrefix is
// false for plain tags, whose whole text is returned as value.
func SplitTag(tag string) (prefix, value string, hasPrefix bool) {
	prefix, value, hasPrefix = strings.Cut(tag, ":")
	if !hasPrefix {
		return "", tag, false
	}
	return prefix, value, true
}

// FixTagTypos corrects common typos in a tag typed by the user
// (doc/data-model.md#input-typo-correction-interface-only):
//   - with no ':', the first ';' becomes ':' ("project;a" → "project:a"),
//   - a ':' directly following the first ':' is dropped ("project::a" → "project:a").
//
// changed reports whether anything was corrected, so the user can be told.
// Interface only: never apply it to stored data, imported ops or grouping.
func FixTagTypos(tag string) (fixed string, changed bool) {
	if i := strings.IndexByte(tag, ':'); i >= 0 {
		if i+1 < len(tag) && tag[i+1] == ':' {
			return tag[:i] + tag[i+1:], true
		}
		return tag, false
	}
	if i := strings.IndexByte(tag, ';'); i >= 0 {
		return tag[:i] + ":" + tag[i+1:], true
	}
	return tag, false
}
