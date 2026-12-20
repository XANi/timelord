package cmd

import (
	"math"
	"strings"
	"testing"
	"text/template"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTemplateArithmetic(t *testing.T) {
	funcs := templateFuncs(time.Now())
	call := func(name string, a, b any) (any, error) {
		return funcs[name].(func(a, b any) (any, error))(a, b)
	}
	for _, tc := range []struct {
		fn   string
		a, b any
		want any
	}{
		{"add", 1, 2, int64(3)},
		{"sub", int64(1), uint8(3), int64(-2)},
		{"mul", 3, 4, int64(12)},
		{"div", 7, 2, int64(3)},
		{"div", -7, 2, int64(-3)},
		{"mod", 65, 60, int64(5)},
		{"mod", -65, 60, int64(-5)},
		{"div", 7.0, 2, 3.5},
		{"mul", 1.5, 2, 3.0},
		{"add", time.Hour, time.Minute, time.Hour + time.Minute},
		{"sub", 3 * time.Hour, time.Hour, 2 * time.Hour},
		{"mul", 2, time.Minute, 2 * time.Minute},
		{"div", time.Hour, 4, 15 * time.Minute},
		{"div", time.Hour, time.Minute, time.Duration(60)},
		{"mul", time.Hour, 1.5, 1.5 * float64(time.Hour)},
		{"add", time.December, 1, int64(13)},
	} {
		got, err := call(tc.fn, tc.a, tc.b)
		require.NoError(t, err, "%s %v %v", tc.fn, tc.a, tc.b)
		assert.Equal(t, tc.want, got, "%s %v %v", tc.fn, tc.a, tc.b)
	}

	for _, tc := range []struct {
		fn   string
		a, b any
		err  string
	}{
		{"div", 1, 0, "div: division by zero"},
		{"div", 1.0, 0, "div: division by zero"},
		{"mod", 1, 0, "mod: division by zero"},
		{"mod", 65.5, 60, "mod needs integers, convert with int first"},
		{"add", "1", 2, `add: 1 (string) is not a number`},
		{"add", 1, nil, `add: <nil> (<nil>) is not a number`},
		{"add", uint64(math.MaxUint64), 1, "is too large"},
	} {
		_, err := call(tc.fn, tc.a, tc.b)
		assert.ErrorContains(t, err, tc.err, "%s %v %v", tc.fn, tc.a, tc.b)
	}
}

func TestTemplateInt(t *testing.T) {
	for in, want := range map[any]int64{
		1.9:                        1,
		-1.9:                       -1,
		float32(2.5):               2,
		int8(-3):                   -3,
		uint(7):                    7,
		time.Duration(1500):        1500,
		(65 * time.Minute).Hours(): 1,
	} {
		got, err := toInt(in)
		require.NoError(t, err, "%v", in)
		assert.Equal(t, want, got, "%v", in)
	}
	for _, in := range []any{"5", nil, math.NaN(), math.Inf(1), 1e19} {
		_, err := toInt(in)
		assert.Error(t, err, "%v", in)
	}
}

// literal types as text/template passes them, as doc/cli.md describes
func TestTemplateLiterals(t *testing.T) {
	tpl := template.Must(template.New("").Funcs(templateFuncs(time.Now())).Parse(
		`{{printf "%T %T %T" (div 120 60) (div 120 60e0) (div .D 60000000000)}}`))
	var buf strings.Builder
	require.NoError(t, tpl.Execute(&buf, map[string]any{"D": 2 * time.Minute}))
	assert.Equal(t, "int64 float64 time.Duration", buf.String())
}
