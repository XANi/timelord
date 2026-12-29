package cmd

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"text/template"
	"time"

	"github.com/XANi/timelord/timespec"
)

// templateFuncs are the functions available in user templates
// (doc/cli.md#template-functions).
func templateFuncs(now time.Time) template.FuncMap {
	return template.FuncMap{
		"dur":   timespec.FormatDuration,
		"clock": func(t time.Time) string { return formatClock(t, now) },
		"dayfmt": func(t time.Time, today, other string) string {
			if isToday(t, now) {
				return t.In(now.Location()).Format(today)
			}
			return t.In(now.Location()).Format(other)
		},
		"isToday": func(t time.Time) bool { return isToday(t, now) },
		"join":    strings.Join,
		"int":     toInt,
		"add": arithmetic("add",
			func(a, b int64) (int64, error) { return a + b, nil },
			func(a, b float64) (float64, error) { return a + b, nil }),
		"sub": arithmetic("sub",
			func(a, b int64) (int64, error) { return a - b, nil },
			func(a, b float64) (float64, error) { return a - b, nil }),
		"mul": arithmetic("mul",
			func(a, b int64) (int64, error) { return a * b, nil },
			func(a, b float64) (float64, error) { return a * b, nil }),
		"div": arithmetic("div",
			func(a, b int64) (int64, error) {
				if b == 0 {
					return 0, errDivisionByZero
				}
				return a / b, nil
			},
			func(a, b float64) (float64, error) {
				if b == 0 {
					return 0, errDivisionByZero
				}
				return a / b, nil
			}),
		"mod": arithmetic("mod",
			func(a, b int64) (int64, error) {
				if b == 0 {
					return 0, errDivisionByZero
				}
				return a % b, nil
			},
			nil),
	}
}

var errDivisionByZero = errors.New("division by zero")

// number is a template value used in arithmetic.
type number struct {
	i       int64
	f       float64
	isFloat bool
	// isDuration keeps time.Duration through integer arithmetic, so the
	// result can still be given to dur.
	isDuration bool
}

func (n number) float() float64 {
	if n.isFloat {
		return n.f
	}
	return float64(n.i)
}

// toNumber accepts any integer or float type. Anything else is an error
// rather than 0, so a mistake in a template is reported.
func toNumber(v any) (number, error) {
	if d, ok := v.(time.Duration); ok {
		return number{i: int64(d), isDuration: true}, nil
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return number{i: rv.Int()}, nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		u := rv.Uint()
		if u > math.MaxInt64 {
			return number{}, fmt.Errorf("%d is too large", u)
		}
		return number{i: int64(u)}, nil
	case reflect.Float32, reflect.Float64:
		return number{f: rv.Float(), isFloat: true}, nil
	}
	return number{}, fmt.Errorf("%v (%T) is not a number", v, v)
}

// toInt converts like Go's int(): floats are cut toward zero, a duration
// becomes nanoseconds.
func toInt(v any) (int64, error) {
	n, err := toNumber(v)
	if err != nil {
		return 0, fmt.Errorf("int: %w", err)
	}
	if !n.isFloat {
		return n.i, nil
	}
	if math.IsNaN(n.f) || n.f >= 1<<63 || n.f < -(1<<63) {
		return 0, fmt.Errorf("int: %v is out of range", n.f)
	}
	return int64(n.f), nil
}

// arithmetic makes a two-operand template function. Integers give an
// integer, as in Go (div truncates); a float operand gives a float; with a
// time.Duration operand an integer result is a time.Duration. A nil floatOp
// means the operation needs integers.
func arithmetic(name string, intOp func(a, b int64) (int64, error), floatOp func(a, b float64) (float64, error)) func(a, b any) (any, error) {
	return func(a, b any) (any, error) {
		x, err := toNumber(a)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		y, err := toNumber(b)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if x.isFloat || y.isFloat {
			if floatOp == nil {
				return nil, fmt.Errorf("%s needs integers, convert with int first", name)
			}
			r, err := floatOp(x.float(), y.float())
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
			return r, nil
		}
		r, err := intOp(x.i, y.i)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if x.isDuration || y.isDuration {
			return time.Duration(r), nil
		}
		return r, nil
	}
}
