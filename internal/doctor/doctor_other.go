//go:build !linux

package doctor

import (
	"context"
	"fmt"
	"io"

	"vpanel/internal/store"
)

// Run is only meaningful on a real installation.
func Run(_ context.Context, _ *store.DB, out io.Writer) int {
	fmt.Fprintln(out, "vpanel doctor chỉ chạy trên Linux.")
	return 1
}
