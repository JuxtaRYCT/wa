package engine

import (
	"fmt"
	"time"

	"golang.org/x/sys/unix"
)

// quarantine marks a download like a browser does, so that macOS checks programs in it
// before they run.
func quarantine(path string) {
	unix.Setxattr(path, "com.apple.quarantine", []byte(fmt.Sprintf("0081;%08x;wa;", time.Now().Unix())), 0)
}
