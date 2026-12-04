package tools

import "context"

func init() {
	openSettings = func(context.Context, string) bool { return false }
}
