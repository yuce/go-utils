// Package props provides a small typed wrapper around map[string]any.
//
// A Props value lets you store heterogeneous values under string keys and
// retrieve them with safe, type-checked helpers that avoid the need for
// manual interface assertions at each call site.
package props

import "fmt"

// Props is a collection of named, heterogeneous values.
//
// It is a defined type based on map[string]any, so it can be passed anywhere
// a plain map is expected, while also providing the typed helper methods
// defined below.
type Props map[string]any

// Wrap converts a plain map[string]any into a Props.
//
// If m is nil, an initialized (empty) Props is returned so that the result
// can always be safely used without a nil check.
func Wrap(m map[string]any) Props {
	if m == nil {
		return map[string]any{}
	}
	return m
}

// Exists reports whether the given key is present in p, regardless of the
// type of the value stored under it.
func (p Props) Exists(key string) bool {
	_, found := p[key]
	return found
}

// Get returns the value stored under key, type-asserted to T.
//
// The second return value is true if the key exists and its value can be
// asserted to T; it is false otherwise (when the key is missing or the value
// has an incompatible type). In that case the zero value of T is returned.
func (p Props) Get[T any](key string) (T, bool) {
	v, found := p[key]
	if found {
		if vv, ok := v.(T); ok {
			return vv, true
		}
	}
	var vd T
	return vd, false
}

// MustGet returns the value stored under key, type-asserted to T.
//
// It panics if the key is not present or if the value stored under it cannot
// be asserted to T. Use Get when you need to handle these cases without a
// panic.
func (p Props) MustGet[T any](key string) T {
	v, found := p[key]
	if found {
		if vv, ok := v.(T); ok {
			return vv
		}
		panic(fmt.Sprintf("MustGet %q: unexpected type", key))
	}
	panic(fmt.Sprintf("MustGet %q: not found", key))

}

// GetOrDefault returns the value stored under key, type-asserted to T.
//
// If the key is missing or its value cannot be asserted to T, dflt is
// returned instead. This never panics.
func (p Props) GetOrDefault[T any](key string, dflt T) T {
	v, found := p[key]
	if found {
		if vv, ok := v.(T); ok {
			return vv
		}
	}
	return dflt
}
