package normalize

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestName(t *testing.T) {
	assert.Equal(t, "installing server", Name("  Installing   SERVER \t"))
	assert.Equal(t, "strasse", Name("Straße"), "full Unicode case folding")
	assert.Equal(t, "Installing SERVER", DisplayName("  Installing   SERVER \t"))
}

func TestTag(t *testing.T) {
	// table from doc/data-model.md#normalization
	for in, want := range map[string]string{
		"client: a ":    "client:a",
		"Client :A":     "client:a",
		"client: a b":   "client:a b",
		"client: ab":    "client:ab",
		"client: a   b": "client:a b",
		" Urgent ":      "urgent",
		"url:http://x":  "url:http://x",
	} {
		got, err := Tag(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}
	d, err := DisplayTag(" Client :  A  b ")
	require.NoError(t, err)
	assert.Equal(t, "Client:A b", d, "display keeps case")
}

func TestTagInvalid(t *testing.T) {
	for in, reason := range map[string]string{
		"":         "empty tag",
		"   ":      "empty tag",
		":a":       "empty prefix",
		" : a":     "empty prefix",
		"client:":  "empty value",
		"client: ": "empty value",
	} {
		_, err := Tag(in)
		var te *InvalidTagError
		require.ErrorAs(t, err, &te, in)
		assert.Equal(t, reason, te.Reason, in)
	}
	_, err := Tag(":a")
	assert.EqualError(t, err, `invalid tag ":a": empty prefix`)
}

func TestSplitTag(t *testing.T) {
	p, v, ok := SplitTag("client:a b")
	assert.Equal(t, []any{"client", "a b", true}, []any{p, v, ok})
	p, v, ok = SplitTag("urgent")
	assert.Equal(t, []any{"", "urgent", false}, []any{p, v, ok})
}

func TestFixTagTypos(t *testing.T) {
	for in, want := range map[string]string{
		"project;a":    "project:a",
		"project::a":   "project:a",
		"project:::1":  "project::1",
		"project:a":    "project:a",
		"a;b:c":        "a;b:c",
		"url:http://x": "url:http://x",
		"urgent":       "urgent",
	} {
		got, changed := FixTagTypos(in)
		assert.Equal(t, want, got, in)
		assert.Equal(t, want != in, changed, in)
	}
}
