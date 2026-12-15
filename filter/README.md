# `filter`

A small, dependency-free package for pattern-based filtering of string-like
values. It compiles simple glob-like patterns into cached regular expressions and
applies them over an iterable sequence of items, returning the values that match
the include rules and survive the exclusion rules.

## Install

```console
$ go get github.com/yuce/go-utils/filter
```

## Quick start

```go
package main

import (
	"fmt"

	"github.com/yuce/go-utils/filter"
)

func main() {
	f := must.Value(filter.NewStringFilter(
		"go_*",     // include anything starting with "go_"
		"^*workspace", // exclude anything containing "workspace"
	))

	items := []string{"go_workspace", "go_mod", "read_file", "write_file"}
	fmt.Println(filter.ApplyToStrings(f, items)) // [go_mod read_file write_file]
}
```

> `NewStringFilter` is a convenience wrapper around
> `New(DefaultExtractString, filters...)`. It exists so most callers never have
> to think about the string extractor — the default one passes values through
> unchanged. For non-string types, pass your own extractor (see below).

## Pattern syntax

Every pattern is one of the following forms. An optional leading `^` marks the
rule as an exclusion; without it the rule is an inclusion.

| Pattern            | Meaning                            | Example               |
|--------------------|------------------------------------|-----------------------|
| `item`             | exact match                        | `hello`               |
| `prefix*`          | starts with `prefix`               | `go_*`                |
| `*suffix`          | ends with `suffix`                 | `*_file`              |
| `*middle*`         | contains `middle` (substring)      | `*test*`              |
| `*`                | matches everything (include all)   | `*`                   |
| `^item`            | exclude exact match                | `^hello`              |
| `^prefix*`         | exclude starts-with                | `^go_*`               |
| `^*suffix`         | exclude ends-with                  | `^*_workspace`        |
| `^*middle*`        | exclude contains                   | `^*test*`             |
| `^`                | exclude everything (no results)    | `^`                   |

Rules are case-sensitive. Only a single `^` is allowed and it must be the very
first character — `^hello^world` and `hello^world` are both rejected.

When multiple inclusion filters are supplied they are combined with **OR** logic
(the union of matched items). Exclusion filters are subtracted afterwards. If
any exclusion rule is an exclude-all (`^`), the result is always empty,
regardless of the include rules.

## API

### Constructors

```go
// New creates a filter for type T. extractFunc converts a value into the
// string that will be matched against the patterns. extractFunc must not be
// nil. The returned Filter is immutable after construction.
func New[T any](extractFunc ExtractStringFunc[T], filters ...string) (*Filter[T], error)

// NewStringFilter is a convenience wrapper around New with the identity
// extractor, suitable for filtering []string.
func NewStringFilter(filters ...string) (*Filter[string], error)
```

### Filtering

```go
// Apply returns a new iterator yielding the items that pass the filter.
// The source iterator is consumed lazily; pass anything implementing
// iter.Seq[T].
func (f *Filter[T]) Apply(itemsIt iter.Seq[T]) iter.Seq[T]

// ApplyToStrings applies the filter to a slice of strings and returns the
// filtered slice. Returns nil if no items match (or the filter is an
// exclude-all / default-exclude-all configuration).
func ApplyToStrings(f *Filter[string], items []string) []string
```

### Types and constants

```go
// Type enumerates the compiled filter shape.
type Type int

const (
	ExactMatch Type = iota // no wildcards
	StartsWith             // single '*' at the end
	EndsWith               // single '*' at the start
	Contains               // '*' at both ends
	AllItems               // '*'
	ExcludeAll             // '^'
)

// CompiledFilter holds the parsed, compiled form of a pattern and exposes a
// stable String() representation useful for caching/printing.
type CompiledFilter struct {
	IsExclusion bool
	FilterType  Type
	Prefix      string
	Suffix      string
	Middle      string
}

// String returns a string representation of CompiledFilter for caching purposes.
func (cf CompiledFilter) String() string

// ExtractStringFunc converts a value into the string used for matching.
type ExtractStringFunc[T any] func(value T) (string, error)

// DefaultExtractString is the identity extractor; pass it (or your own) to New.
func DefaultExtractString(v string) (string, error)

// EI is a type alias for iters.ErrItem[T], exported for convenience.
type EI[T any] = iters.ErrItem[T]
```

## Custom extractors

`filter` is generic over the item type; give it a function that turns any type
into a string to match against:

```go
type User struct {
	Name string
	Role string
}

f, err := filter.New(func(u User) (string, error) {
	return u.Name, nil
}, "admin_*")
if err != nil {
	// invalid pattern
}

users := []User{{Name: "admin_jane"}, {Name: "guest_mike"}}
result := filter.ApplyToStrings(f, users) // hmm, ApplyToStrings is string-specific
```

For non-string item types use `Apply` and collect:

```go
result := slices.Collect(f.Apply(iter.Values(users)))
```

## Examples

### Filter file names

```go
f, err := filter.New(filter.DefaultExtractString, "*_test.go", "^*_old")
if err != nil {
	panic(err)
}
files := []string{"main.go", "user_test.go", "legacy_old.go", "readme.md"}
fmt.Println(filter.ApplyToStrings(f, files)) // [user_test.go]
```

### Exclude-all wins

```go
f, _ := filter.New(filter.DefaultExtractString, "*", "^")
fmt.Println(filter.ApplyToStrings(f, []string{"a", "b", "c"})) // []
```

### Streaming over an iterator

`Apply` is lazy, so it pairs nicely with `iters`:

```go
items := iters.FromChan(chan string{})
out := f.Apply(items) // iter.Seq[string]
```

## Error handling

`New` and `NewStringFilter` return an error for:

- a nil extractor (`filter.New` requires a non-nil `extractFunc`),
- an empty pattern (`""`),
- a malformed pattern: multiple or misplaced `^` characters
  (`^hello^world`, `hello^world`), or a single `*` in the middle that is not
  both-at-boundaries (`a*b*c`).

`Apply` and `ApplyToStrings` never return errors; extraction failures for an
item are silently skipped (a known limitation — see "Notes").

## Notes and limitations

- Matching is **case-sensitive** and done with compiled regular expressions, so
  metacharacters in patterns are treated literally (escaped via
  `regexp.QuoteMeta`).
- If the extractor returns an error for an item, that item is skipped. This is
  silent by design; surface extraction errors at construction time where
  possible.
- `ApplyToStrings` returns `nil` when there are no matches. Distinguish that
  from an actual empty input slice if it matters — both are "nothing matched".
- The compiled regular expressions are currently not exposed for reuse; the
  `CompiledFilter.String()` form is the intended cache key.
