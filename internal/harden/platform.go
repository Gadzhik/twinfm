package harden

import (
	"context"
	"runtime"
)

func platformChecks(ctx context.Context) []Check {
	switch runtime.GOOS {
	case "linux":
		return linuxChecks(ctx)
	case "windows":
		return windowsChecks(ctx)
	}
	return []Check{{Area: "System", Title: "This system", Status: Unknown, Detail: "checks are written for Linux and Windows"}}
}
