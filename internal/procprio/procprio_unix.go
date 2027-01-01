//go:build !windows

package procprio

import (
	"os/exec"
	"syscall"
)

// PrepareCommand puts the subprocess in its own process group so signals target it cleanly.
func PrepareCommand(cmd *exec.Cmd, lowPriority bool) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid: true,
	}
}

// PostStart lowers scheduling priority (nice +15) on Unix/Linux.
func PostStart(pid int, lowPriority bool) {
	if !lowPriority || pid <= 0 {
		return
	}
	_ = syscall.Setpriority(syscall.PRIO_PROCESS, pid, 15)
}

// SuspendProcess pauses a running Unix process group via SIGSTOP.
func SuspendProcess(pid int) error {
	if pid <= 0 {
		return nil
	}
	return syscall.Kill(-pid, syscall.SIGSTOP)
}

// ResumeProcess resumes a paused Unix process group via SIGCONT.
func ResumeProcess(pid int) error {
	if pid <= 0 {
		return nil
	}
	return syscall.Kill(-pid, syscall.SIGCONT)
}

// KillProcess forcefully terminates the entire Unix process group.
func KillProcess(pid int) error {
	if pid <= 0 {
		return nil
	}
	_ = syscall.Kill(-pid, syscall.SIGCONT)
	return syscall.Kill(-pid, syscall.SIGKILL)
}
