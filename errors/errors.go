package errors

import (
	"fmt"

	"github.com/yuce/go-utils/source"
)

type Error struct {
	Text       string
	Location   source.FileLine
	Notes      string
	InnerError error
}

func (e Error) Error() string {
	if e.InnerError != nil {
		return fmt.Sprintf("%s: %s", e.Text, e.Error())
	}
	return e.Text
}
