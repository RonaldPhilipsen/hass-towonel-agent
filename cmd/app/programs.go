package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// These numbers are from linux/prctl.h.
const (
	prCapBSetDrop   = 24
	prSetNoNewPrivs = 38
)

// dropPrivileges makes sure that no program of the app can get capabilities. This
// program keeps its own, because it must read the key and change the user.
func dropPrivileges() error {
	for capability := uintptr(0); ; capability++ {
		_, _, errno := syscall.AllThreadsSyscall6(syscall.SYS_PRCTL, prCapBSetDrop, capability, 0, 0, 0, 0)
		if errno == syscall.EINVAL && capability > 0 {
			break // The kernel has no more capabilities.
		}
		if errno != 0 {
			return fmt.Errorf("cannot drop capability %d: %w", capability, errno)
		}
	}
	if _, _, errno := syscall.AllThreadsSyscall6(syscall.SYS_PRCTL, prSetNoNewPrivs, 1, 0, 0, 0, 0); errno != 0 {
		return fmt.Errorf("cannot set no_new_privs: %w", errno)
	}
	return nil
}

// asUser makes a command run as this user and with only this environment.
func asUser(user uint32, cmd *exec.Cmd, env []string) *exec.Cmd {
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: user, Gid: user}}
	return cmd
}

// program is a program that must run as long as the app runs.
type program struct {
	name string
	cmd  *exec.Cmd
	done chan struct{}
}

// start starts a program. When the program stops, its name goes to stopped.
func start(name string, cmd *exec.Cmd, stopped chan<- string) (*program, error) {
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("cannot start %s: %w", name, err)
	}
	p := &program{name: name, cmd: cmd, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait() // Each stop is a problem, also one with exit code 0.
		close(p.done)
		stopped <- name
	}()
	return p, nil
}

// stopAll stops the programs, and kills them after the time limit.
func stopAll(programs []*program, limit time.Duration) {
	for _, p := range programs {
		if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
			logf("cannot stop %s: %v", p.name, err)
		}
	}
	deadline := time.After(limit)
	for _, p := range programs {
		select {
		case <-p.done:
		case <-deadline:
			for _, late := range programs {
				_ = late.cmd.Process.Kill()
			}
			<-p.done
		}
	}
}
