package boxchannel

import (
	"context"
	"io"
	"os"
)

// Supervise declares the child lifecycle boundary for the acceptance tests.
func Supervise(_ context.Context, _ []string, _, _ io.Writer, _ <-chan os.Signal) (int, error) {
	return 0, nil
}
