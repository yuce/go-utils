package props_test

import (
	"strings"
	"testing"

	"github.com/yuce/go-utils/assert"
	"github.com/yuce/go-utils/props"
)

// testProps builds a Props populated with values of different types so that
// the tests can exercise both type matches and mismatches.
func testProps() props.Props {
	return props.Wrap(map[string]any{
		"name":  "alice",
		"age":   30,
		"admin": true,
		"score": 98.5,
	})
}

func TestWrap_Nil(t *testing.T) {
	p := props.Wrap(nil)
	if p == nil {
		t.Fatal("expected a non-nil Props for a nil input map")
	}
	if len(p) != 0 {
		t.Fatalf("expected an empty Props, got %d entries", len(p))
	}
}

func TestWrap_NonNil(t *testing.T) {
	m := map[string]any{"a": 1}
	p := props.Wrap(m)
	if p["a"] != 1 {
		t.Fatalf("expected value 1 for key %q, got %v", "a", p["a"])
	}
}

func TestExists(t *testing.T) {
	p := testProps()
	testCases := []struct {
		name string
		key  string
		want bool
	}{
		{name: "present string value", key: "name", want: true},
		{name: "present int value", key: "age", want: true},
		{name: "missing key", key: "nope", want: false},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := p.Exists(tc.key)
			assert.True(got == tc.want)
		})
	}
}

func TestGet_String(t *testing.T) {
	p := testProps()
	v, ok := p.Get[string]("name")
	assert.True(ok)
	assert.StringEqual(v, "alice")
}

func TestGet_Int(t *testing.T) {
	p := testProps()
	v, ok := p.Get[int]("age")
	assert.True(ok)
	assert.IntEqual(v, 30)
}

func TestGet_Bool(t *testing.T) {
	p := testProps()
	v, ok := p.Get[bool]("admin")
	assert.True(ok)
	assert.True(v == true)
}

func TestGet_Float64(t *testing.T) {
	p := testProps()
	v, ok := p.Get[float64]("score")
	assert.True(ok)
	if v != 98.5 {
		t.Fatalf("expected 98.5, got %v", v)
	}
}

func TestGet_MissingKey(t *testing.T) {
	p := testProps()
	v, ok := p.Get[string]("nope")
	assert.False(ok)
	assert.StringEqual(v, "")
}

func TestGet_TypeMismatch(t *testing.T) {
	p := testProps()
	// "age" holds an int, so it cannot be asserted to string.
	v, ok := p.Get[string]("age")
	assert.False(ok)
	assert.StringEqual(v, "")
}

func TestMustGet_Success(t *testing.T) {
	p := testProps()
	v := p.MustGet[string]("name")
	assert.StringEqual(v, "alice")
}

func TestMustGet_MissingKeyPanics(t *testing.T) {
	p := testProps()
	_, panicked := mustPanic(func() {
		p.MustGet[string]("nope")
	})
	if !panicked {
		t.Fatal("expected MustGet to panic for a missing key")
	}
}

func TestMustGet_TypeMismatchPanics(t *testing.T) {
	p := testProps()
	msg, panicked := mustPanic(func() {
		p.MustGet[string]("age")
	})
	if !panicked {
		t.Fatal("expected MustGet to panic for a type mismatch")
	}
	if !strings.Contains(msg, "unexpected type") {
		t.Fatalf("expected an 'unexpected type' panic message, got %q", msg)
	}
}

func TestGetOrDefault_Found(t *testing.T) {
	p := testProps()
	v := p.GetOrDefault[string]("name", "default")
	assert.StringEqual(v, "alice")
}

func TestGetOrDefault_MissingKey(t *testing.T) {
	p := testProps()
	v := p.GetOrDefault[string]("nope", "default")
	assert.StringEqual(v, "default")
}

func TestGetOrDefault_TypeMismatch(t *testing.T) {
	p := testProps()
	v := p.GetOrDefault[string]("age", "default")
	assert.StringEqual(v, "default")
}

// mustPanic runs f and reports whether it panicked. If it did, the panic value
// (as a string when possible) is returned.
func mustPanic(f func()) (msg string, panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			panicked = true
			switch v := r.(type) {
			case string:
				msg = v
			default:
				msg = ""
			}
		}
	}()
	f()
	return msg, false
}
