package filter_test

import (
	"testing"

	"github.com/yuce/go-utils/assert"
	"github.com/yuce/go-utils/must"

	"github.com/yuce/go-utils/filter"
)

// TestFilterStrings_Example tests the example from requirements
func TestFilterStrings_Example(t *testing.T) {
	f := must.Value(filter.NewStringFilter(
		"go_*",
		"^*workspace",
		"*_file",
	))
	result := filter.ApplyToStrings(f, []string{
		"go_workspace",
		"go_mod",
		"read_file",
		"write_file",
		"web_search",
	})
	expected := []string{"go_mod", "read_file", "write_file"}
	assert.SliceEqual(expected, result)
}

// TestFilterStrings_ExcludeAllOverride tests that ^ overrides all other rules
func TestFilterStrings_ExcludeAllOverride(t *testing.T) {
	items := []string{"a", "b", "c"}
	f := must.Value(filter.NewStringFilter("*", "^"))
	result := filter.ApplyToStrings(f, items)
	// exclude all should return empty slice
	assert.IntEqual(0, len(result))
}

// TestFilterStrings_ExactMatchInclusion tests exact match inclusion
func TestFilterStrings_ExactMatchInclusion(t *testing.T) {
	tests := []struct {
		name     string
		items    []string
		filter   string
		expected []string
	}{
		{
			name:     "exact match single item",
			items:    []string{"hello", "world", "test"},
			filter:   "hello",
			expected: []string{"hello"},
		},
		{
			name:     "no exact match",
			items:    []string{"hello", "world", "test"},
			filter:   "foo",
			expected: nil,
		},
		{
			name:     "case sensitive - no match uppercase",
			items:    []string{"Hello", "WORLD", "TEST"},
			filter:   "hello",
			expected: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := must.Value(filter.NewStringFilter(tt.filter))
			result := filter.ApplyToStrings(f, tt.items)
			assert.SliceEqual(tt.expected, result)
		})
	}
}

// TestFilterStrings_WildcardAll tests wildcard all (*)
func TestFilterStrings_WildcardAll(t *testing.T) {
	tests := []struct {
		name     string
		items    []string
		expected []string
	}{
		{
			name:     "wildcard all matches everything",
			items:    []string{"a", "b", "c"},
			expected: []string{"a", "b", "c"},
		},
		{
			name:     "wildcard all with empty items",
			items:    []string{},
			expected: nil,
		},
	}
	f := must.Value(filter.NewStringFilter("*"))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := filter.ApplyToStrings(f, tt.items)
			assert.SliceEqual(tt.expected, result)
		})
	}
}

// TestFilterStrings_PrefixMatch tests prefix matching (PREFIX*)
func TestFilterStrings_PrefixMatch(t *testing.T) {
	tests := []struct {
		name     string
		items    []string
		pattern  string
		expected []string
	}{
		{
			name:     "prefix match go_",
			items:    []string{"go_mod", "go_workspace", "read_file", "write_file"},
			pattern:  "go_*",
			expected: []string{"go_mod", "go_workspace"},
		},
		{
			name:     "prefix match single char",
			items:    []string{"a_test", "b_test", "c_other"},
			pattern:  "a*",
			expected: []string{"a_test"},
		},
		{
			name:     "no prefix match",
			items:    []string{"hello", "world"},
			pattern:  "foo*",
			expected: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := must.Value(filter.NewStringFilter(tt.pattern))
			result := filter.ApplyToStrings(f, tt.items)
			assert.SliceEqual(tt.expected, result)
		})
	}
}

// TestFilterStrings_SuffixMatch tests suffix matching (*SUFFIX)
func TestFilterStrings_SuffixMatch(t *testing.T) {
	tests := []struct {
		name     string
		items    []string
		pattern  string
		expected []string
	}{
		{
			name:     "suffix match _file",
			items:    []string{"read_file", "write_file", "go_mod", "web_search"},
			pattern:  "*_file",
			expected: []string{"read_file", "write_file"},
		},
		{
			name:     "suffix match ends with test",
			items:    []string{"mytest", "atest", "other"},
			pattern:  "*test",
			expected: []string{"mytest", "atest"},
		},
		{
			name:     "no suffix match",
			items:    []string{"hello", "world"},
			pattern:  "*foo",
			expected: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := must.Value(filter.NewStringFilter(tt.pattern))
			result := filter.ApplyToStrings(f, tt.items)
			assert.SliceEqual(tt.expected, result)
		})
	}
}

// TestFilterStrings_ContainsMatch tests middle/contains matching (*MIDDLE*)
func TestFilterStrings_ContainsMatch(t *testing.T) {
	tests := []struct {
		name     string
		items    []string
		pattern  string
		expected []string
	}{
		{
			name:     "contains test",
			items:    []string{"unit_test", "testing", "hello_world"},
			pattern:  "*test*",
			expected: []string{"unit_test", "testing"},
		},
		{
			name:     "contains single char",
			items:    []string{"abc", "def", "aef"},
			pattern:  "*e*",
			expected: []string{"def", "aef"},
		},
		{
			name:     "no contains match",
			items:    []string{"hello", "world"},
			pattern:  "*xyz*",
			expected: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := must.Value(filter.NewStringFilter(tt.pattern))
			result := filter.ApplyToStrings(f, tt.items)
			assert.SliceEqual(tt.expected, result)
		})
	}
}

// TestFilterStrings_ExactExclusion tests exact match exclusion (^ITEM)
func TestFilterStrings_ExactExclusion(t *testing.T) {
	tests := []struct {
		name     string
		items    []string
		filter   string
		expected []string
	}{
		{
			name:     "exclude hello",
			items:    []string{"hello", "world", "test"},
			filter:   "^hello",
			expected: []string{"world", "test"},
		},
		{
			name:     "exclude containing something",
			items:    []string{"something1", "something2", "other"},
			filter:   "^*something*",
			expected: []string{"other"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := must.Value(filter.NewStringFilter(tt.filter))
			result := filter.ApplyToStrings(f, tt.items)
			assert.SliceEqual(tt.expected, result)
		})
	}
}

// TestFilterStrings_PrefixExclusion tests prefix exclusion (^PREFIX*)
func TestFilterStrings_PrefixExclusion(t *testing.T) {
	tests := []struct {
		name     string
		items    []string
		pattern  string
		expected []string
	}{
		{
			name:     "exclude go_ prefix",
			items:    []string{"go_mod", "go_workspace", "read_file", "write_file"},
			pattern:  "^go_*",
			expected: []string{"read_file", "write_file"},
		},
		{
			name:     "exclude single char prefix",
			items:    []string{"a_test", "b_test", "c_other"},
			pattern:  "^a*",
			expected: []string{"b_test", "c_other"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := must.Value(filter.NewStringFilter(tt.pattern))
			result := filter.ApplyToStrings(f, tt.items)
			assert.SliceEqual(tt.expected, result)
		})
	}
}

// TestFilterStrings_SuffixExclusion tests suffix exclusion (^*SUFFIX)
func TestFilterStrings_SuffixExclusion(t *testing.T) {
	tests := []struct {
		name     string
		items    []string
		pattern  string
		expected []string
	}{
		{
			name:     "exclude _workspace suffix",
			items:    []string{"go_workspace", "web_search", "read_file"},
			pattern:  "^*_workspace",
			expected: []string{"web_search", "read_file"},
		},
		{
			name:     "exclude ends with test",
			items:    []string{"mytest", "atest", "other"},
			pattern:  "^*test",
			expected: []string{"other"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := must.Value(filter.NewStringFilter(tt.pattern))
			result := filter.ApplyToStrings(f, tt.items)
			assert.SliceEqual(tt.expected, result)
		})
	}
}

// TestFilterStrings_ContainsExclusion tests contains exclusion (^*MIDDLE*)
func TestFilterStrings_ContainsExclusion(t *testing.T) {
	tests := []struct {
		name     string
		items    []string
		pattern  string
		expected []string
	}{
		{
			name:     "exclude containing test",
			items:    []string{"unit_test", "testing", "hello_world"},
			pattern:  "^*test*",
			expected: []string{"hello_world"},
		},
		{
			name:     "exclude containing single char",
			items:    []string{"abc", "def", "aef"},
			pattern:  "^*e*",
			expected: []string{"abc"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := must.Value(filter.NewStringFilter(tt.pattern))
			result := filter.ApplyToStrings(f, tt.items)
			assert.SliceEqual(tt.expected, result)
		})
	}
}

// TestFilterStrings_MultipleFilters tests multiple inclusion filters with OR logic
func TestFilterStrings_MultipleFilters(t *testing.T) {
	tests := []struct {
		name     string
		items    []string
		filters  []string
		expected []string
	}{
		{
			name:     "multiple prefix matches",
			items:    []string{"go_mod", "read_file", "python_script", "write_file"},
			filters:  []string{"go_*", "*file"},
			expected: []string{"go_mod", "read_file", "write_file"},
		},
		{
			name:     "mixed patterns",
			items:    []string{"a1", "b2", "c3", "d4"},
			filters:  []string{"a*", "*3"},
			expected: []string{"a1", "c3"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := must.Value(filter.NewStringFilter(tt.filters...))
			result := filter.ApplyToStrings(f, tt.items)
			assert.SliceEqual(tt.expected, result)
		})
	}
}

// TestFilterStrings_MixedInclusionExclusion tests mixed inclusion and exclusion filters
func TestFilterStrings_MixedInclusionExclusion(t *testing.T) {
	tests := []struct {
		name     string
		items    []string
		filters  []string
		expected []string
	}{
		{
			name:     "include prefix exclude suffix",
			items:    []string{"go_workspace", "go_mod", "web_search", "read_file"},
			filters:  []string{"go_*", "^*_workspace"},
			expected: []string{"go_mod"},
		},
		{
			name:     "exclude matching include",
			items:    []string{"hello", "world", "test"},
			filters:  []string{"*o*", "^world"},
			expected: []string{"hello"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := must.Value(filter.NewStringFilter(tt.filters...))
			result := filter.ApplyToStrings(f, tt.items)
			assert.SliceEqual(tt.expected, result)
		})
	}
}

// TestFilterStrings_EmptyInputs tests empty input slices
func TestFilterStrings_EmptyInputs(t *testing.T) {
	tests := []struct {
		name        string
		items       []string
		filters     []string
		expectError bool
	}{
		{
			name:        "nil items",
			items:       nil,
			filters:     []string{"*"},
			expectError: false,
		},
		{
			name:        "empty items",
			items:       []string{},
			filters:     []string{"*"},
			expectError: false,
		},
		{
			name:        "nil filters",
			items:       []string{"a", "b"},
			filters:     nil,
			expectError: false,
		},
		{
			name:        "empty filters",
			items:       []string{"a", "b"},
			filters:     []string{},
			expectError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := must.Value(filter.NewStringFilter(tt.filters...))
			result := filter.ApplyToStrings(f, tt.items)
			// All these should return nil (no matches or default exclude-all)
			if result != nil {
				t.Errorf("Expected nil result for edge case, got %v", result)
			}
		})
	}
}

// TestFilterStrings_NoMatches tests scenario with no matching items
func TestFilterStrings_NoMatches(t *testing.T) {
	f := must.Value(filter.NewStringFilter("xyz*"))
	result := filter.ApplyToStrings(f, []string{"a", "b", "c"})
	if result != nil {
		t.Errorf("Expected nil when no matches, got %v", result)
	}
}

// TestFilterStrings_OrderPreservation tests that original order is preserved
func TestFilterStrings_OrderPreservation(t *testing.T) {
	f := must.Value(filter.NewStringFilter("a*", "*b"))
	result := filter.ApplyToStrings(f, []string{"z", "a", "m", "b"})
	assert.SliceEqual([]string{"a", "b"}, result)
}

// TestFilterStrings_InvalidFilters tests invalid filter formats
func TestFilterStrings_InvalidFilters(t *testing.T) {
	tests := []struct {
		name   string
		filter string
	}{
		{
			name:   "multiple carets",
			filter: "^hello^world",
		},
		{
			name:   "caret in middle",
			filter: "hello^world",
		},
		{
			name:   "single wildcard in middle without proper boundaries",
			filter: "a*b*c", // This has 2 wildcards but doesn't start and end with *
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := filter.NewStringFilter(tt.filter)
			if err == nil {
				t.Errorf("Expected error for invalid filter '%s', got none", tt.filter)
			}
		})
	}
}

// TestFilterStrings_CaseSensitivity verifies case-sensitive matching
func TestFilterStrings_CaseSensitivity(t *testing.T) {
	items := []string{"Hello", "HELLO", "hello", "World"}
	// Exact match should be case sensitive
	f := must.Value(filter.NewStringFilter("hello"))
	result := filter.ApplyToStrings(f, items)
	if len(result) != 1 || result[0] != "hello" {
		t.Errorf("Case sensitive exact match failed. Expected ['hello'], got %v", result)
	}
	// Prefix match should also be case sensitive
	f = must.Value(filter.NewStringFilter("H*"))
	result = filter.ApplyToStrings(f, items)
	assert.SliceEqual([]string{"Hello", "HELLO"}, result)
}
