//go:build windows

package procprio

import (
	"fmt"
	"os/exec"
	"syscall"
)

const (
	belowNormalPriorityClass = 0x00004000
	createNoWindow           = 0x08000000
	processSuspendResume     = 0x0800
)

var (
	ntdll            = syscall.NewLazyDLL("ntdll.dll")
	procNtSuspend    = ntdll.NewProc("NtSuspendProcess")
	procNtResume     = ntdll.NewProc("NtResumeProcess")
)

// PrepareCommand configures low process priority and avoids console popups on Windows.
func PrepareCommand(cmd *exec.Cmd, lowPriority bool) {
	var flags uint32 = createNoWindow
	if lowPriority {
		flags |= belowNormalPriorityClass
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: flags,
	}
}

// PostStart is a no-op on Windows because priority is set via CreationFlags.
func PostStart(pid int, lowPriority bool) {}

// SuspendProcess suspends all threads of a running Windows process.
func SuspendProcess(pid int) error {
	h, err := syscall.OpenProcess(processSuspendResume, false, uint32(pid))
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(h)
	r1, _, _ := procNtSuspend.Call(uintptr(h))
	if r1 != 0 {
		return fmt.Errorf("NtSuspendProcess returned status 0x%x", r1)
	}
	return nil
}

// ResumeProcess resumes a previously suspended Windows process.
func ResumeProcess(pid int) error {
	h, err := syscall.OpenProcess(processSuspendResume, false, uint32(pid))
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(h)
	r1, _, _ := procNtResume.Call(uintptr(h))
	if r1 != 0 {
		return fmt.Errorf("NtResumeProcess returned status 0x%x", r1)
	}
	return nil
}

// KillProcess forcefully terminates a Windows process (resuming first if suspended).
func KillProcess(pid int) error {
	if pid <= 0 {
		return nil
	}
	_ = ResumeProcess(pid)
	h, err := syscall.OpenProcess(syscall.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(h)
	return syscall.TerminateProcess(h, 1)
}
