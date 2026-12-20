package pluginmanager

import (
	"context"
	"os/exec"
)

func pluginCommand(ctx context.Context, path string) (*exec.Cmd, error) {
	return exec.CommandContext(ctx, path), nil
}
