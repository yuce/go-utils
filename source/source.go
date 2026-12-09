package source

import "runtime"

type FileLine struct {
	Path string
	Line int
}

func CurrentLocation(depth int) FileLine {
	_, fn, line, _ := runtime.Caller(depth + 1)
	return FileLine{
		Path: fn,
		Line: line,
	}
}
