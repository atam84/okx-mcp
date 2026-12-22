//go:build !windows

package pluginmanager

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"syscall"
)

// pluginCommand limits CPU time to the plugin's timeout, in seconds.
func pluginCommand(ctx context.Context, path string, cpu int) (*exec.Cmd, error) {
	cmd := exec.CommandContext(ctx, path)
	if runtime.GOOS == "linux" {
		const limiter = "/usr/bin/prlimit"
		if _, err := os.Stat(limiter); err != nil {
			return nil, errors.New("local Linux execution requires /usr/bin/prlimit")
		}
		cmd = exec.CommandContext(ctx, limiter, "--as=2147483648", "--cpu="+strconv.Itoa(cpu), "--core=0", "--", path)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if err == syscall.ESRCH {
			return os.ErrProcessDone
		}
		return err
	}
	return cmd, nil
}
