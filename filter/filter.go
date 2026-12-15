package filter

import (
	"errors"
	"fmt"
	"iter"
	"regexp"
	"slices"

	"github.com/yuce/go-utils/iters"
)

// Type defines the type of filter pattern
type Type int

const (
	ExactMatch Type = iota
	StartsWith
	EndsWith
	Contains
	AllItems
	ExcludeAll
)

// CompiledFilter represents a parsed and compiled filter pattern
type CompiledFilter struct {
	IsExclusion bool
	FilterType  Type
	Prefix      string
	Suffix      string
	Middle      string
}

// String returns a string representation of CompiledFilter for caching purposes
func (cf CompiledFilter) String() string {
	return fmt.Sprintf("excl:%v|type:%d|p:%s|s:%s|m:%s",
		cf.IsExclusion, cf.FilterType, cf.Prefix, cf.Suffix, cf.Middle)
}

type EI[T any] = iters.ErrItem[T]

type ExtractStringFunc[T any] func(value T) (string, error)

func DefaultExtractString(v string) (string, error) {
	return v, nil
}

type Filter[T any] struct {
	includeFilters []*regexp.Regexp
	excludeFilters []*regexp.Regexp
	hasExcludeAll  bool
	f              ExtractStringFunc[T]
}

func NewStringFilter(filters ...string) (*Filter[string], error) {
	return New(DefaultExtractString, filters...)
}

func New[T any](extractFunc ExtractStringFunc[T], filters ...string) (*Filter[T], error) {
	if extractFunc == nil {
		return nil, errors.New("filter.New: extractFunc is required")
	}
	f := Filter[T]{
		f:             extractFunc,
		hasExcludeAll: len(filters) == 0,
	}
	for _, filter := range filters {
		cf, err := parseFilter(filter)
		if err != nil {
			return nil, fmt.Errorf("invalid filter %q", filter)
		}
		pattern, err := compilePattern(cf)
		if err != nil {
			return nil, fmt.Errorf("invalid filter %q", filter)
		}
		if cf.IsExclusion {
			f.excludeFilters = append(f.excludeFilters, pattern)
			// Check if this is an exclude-all pattern (^)
			if cf.FilterType == ExcludeAll && cf.Prefix == "" && cf.Suffix == "" && cf.Middle == "" {
				f.hasExcludeAll = true
			}
		} else {
			f.includeFilters = append(f.includeFilters, pattern)
		}
	}
	return &f, nil
}

func (f *Filter[T]) Apply(itemsIt iter.Seq[T]) iter.Seq[T] {
	return func(yield func(T) bool) {
		// If ^ (exclude all) is present, return empty set
		if f.hasExcludeAll {
			return
		}
		if len(f.includeFilters) > 0 {
			for item := range itemsIt {
				s, err := f.f(item)
				if err != nil {
					// XXX:
					continue
				}
				for _, pattern := range f.includeFilters {
					if pattern.MatchString(s) {
						if !f.isExcluded(s) {
							if !yield(item) {
								return
							}
						}
						break
					}
				}
			}
			return
		}
		for item := range itemsIt {
			s, err := f.f(item)
			if err != nil {
				// XXX:
				continue
			}
			if !f.isExcluded(s) {
				if !yield(item) {
					return
				}
			}
		}
	}
}

func (f *Filter[T]) isExcluded(s string) bool {
	for _, ep := range f.excludeFilters {
		if ep.MatchString(s) {
			return true
		}
	}
	return false
}

// ApplyToStrings filters a slice of strings based on provided filter patterns.
// Filters are combined using OR logic (union of matched items minus excluded items).
// Returns nil if no items match after filtering.
func ApplyToStrings(f *Filter[string], items []string) []string {
	if f == nil {
		return nil
	}
	return slices.Collect(f.Apply(slices.Values(items)))
}

// parseFilter determines the type of filter and extracts components
func parseFilter(filter string) (CompiledFilter, error) {
	// Validate basic structure - must not be empty
	if filter == "" {
		return CompiledFilter{}, errors.New("empty filter")
	}
	// Count ^ characters - only one allowed at start for exclusion
	caretCount := 0
	for i := 0; i < len(filter); i++ {
		if filter[i] == '^' {
			caretCount++
			if caretCount > 1 || i != 0 {
				return CompiledFilter{}, fmt.Errorf("malformed pattern with multiple or misplaced carets in '%s'", filter)
			}
		}
	}
	isExclusion := caretCount > 0
	pattern := filter
	if isExclusion {
		pattern = filter[1:]
	}
	// Handle special case: just "^" means exclude all
	if filter == "^" {
		return CompiledFilter{IsExclusion: true, FilterType: ExcludeAll}, nil
	}
	// Handle special case: just "*" matches everything (include all)
	if pattern == "*" && !isExclusion {
		return CompiledFilter{IsExclusion: false, FilterType: AllItems}, nil
	}
	// Count wildcards
	wildcardCount := 0
	firstWildcard := -1
	lastWildcard := -1
	for i := 0; i < len(pattern); i++ {
		if pattern[i] == '*' {
			wildcardCount++
			if firstWildcard == -1 {
				firstWildcard = i
			}
			lastWildcard = i
		}
	}
	cf := CompiledFilter{IsExclusion: isExclusion}
	switch wildcardCount {
	case 0:
		// Exact match - no wildcards
		cf.FilterType = ExactMatch
		cf.Prefix = pattern
	case 1:
		// Single wildcard
		if firstWildcard == 0 {
			// Pattern is *SUFFIX
			suffix := pattern[1:]
			if suffix == "" {
				// Just "*" matches everything
				cf.FilterType = AllItems
			} else {
				cf.FilterType = EndsWith
				cf.Suffix = suffix
			}
		} else if lastWildcard == len(pattern)-1 {
			// Pattern is PREFIX*
			prefix := pattern[:firstWildcard]
			if prefix == "" {
				// Just "*" matches everything
				cf.FilterType = AllItems
			} else {
				cf.FilterType = StartsWith
				cf.Prefix = prefix
			}
		} else {
			// Wildcard in middle but not at boundaries - this would be like "a*b*c" which has 2+ stars
			// With single star in middle, it's invalid
			return CompiledFilter{}, fmt.Errorf("invalid filter: %s", filter)
		}
	default:
		// Multiple wildcards (>= 2)
		// Valid patterns: *MIDDLE*, ** (both at boundaries), *PREFIX*SUFFIX, etc.
		if firstWildcard == 0 && lastWildcard == len(pattern)-1 {
			// Pattern starts with * and ends with *
			middle := pattern[firstWildcard+1 : lastWildcard]
			if middle == "" {
				// "**" or similar matches everything
				cf.FilterType = AllItems
			} else {
				cf.FilterType = Contains
				cf.Middle = middle
			}
		} else {
			// Wildcards not both at start and end - could be malformed
			// For example: "*abc*" is valid (*abc*), but "abc*" is already handled above
			// If we have multiple wildcards but they don't span the whole string, it's likely invalid
			return CompiledFilter{}, fmt.Errorf("invalid filter: %s", filter)
		}
	}
	return cf, nil
}

// compilePattern creates a regex pattern from compiled filter components
func compilePattern(cf CompiledFilter) (*regexp.Regexp, error) {
	//key := cf.String()
	// Check cache first
	//if cached, ok := compileCache[key]; ok {
	//	return cached, nil
	//}
	var pattern string
	switch cf.FilterType {
	case ExactMatch:
		pattern = "^" + regexp.QuoteMeta(cf.Prefix) + "$"
	case StartsWith:
		pattern = "^" + regexp.QuoteMeta(cf.Prefix) + ".*"
	case EndsWith:
		pattern = ".*" + regexp.QuoteMeta(cf.Suffix) + "$"
	case Contains:
		pattern = ".*" + regexp.QuoteMeta(cf.Middle) + ".*"
	case AllItems:
		pattern = ".*"
	case ExcludeAll:
		// Match anything to exclude all
		pattern = "."
	default:
		return nil, errors.New("unknown filter type")
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	// Cache the result
	//compileCache[key] = re
	return re, nil
}
