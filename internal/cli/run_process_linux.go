package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func configureRunProcess(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{}
	// The supervisor owns cancellation. exec must not kill or reap the
	// leader while process-group signals are still possible.
	cmd.Cancel = nil
	// A controlling terminal delivers input and job-control signals to the
	// inherited foreground group. Moving only the child breaks reads (SIGTTIN);
	// transferring the terminal instead would hide Ctrl-C from the wrapper.
	// Keep that group untouched, including when stdin is redirected and the
	// agent opens /dev/tty. We may signal a group only when we created it.
	terminal, err := os.OpenFile("/dev/tty", os.O_RDONLY|syscall.O_NOCTTY, 0)
	if err == nil {
		return terminal.Close()
	}
	if errors.Is(err, syscall.ENXIO) {
		cmd.SysProcAttr.Setpgid = true
		return nil
	}
	// If terminal discovery is unavailable, retaining the inherited group is
	// safe for input and signal ownership. Report the error, but do not make
	// access to /dev/tty a new prerequisite for running an agent.
	return err
}

// superviseRunProcess runs alongside the synchronous collector. Only the
// collector touches evidence and output; settlement joins this supervisor
// before executeRun calls Wait or closes evidence. WNOWAIT pins the leader's
// PID even if it exits first, so a later group signal cannot target a reused ID.
func superviseRunProcess(ctx context.Context, cmd *exec.Cmd, stdout io.Closer) func(error) runShutdown {
	collected := make(chan error, 1)
	settled := make(chan runShutdown, 1)
	exited := make(chan error, 1)
	go func() {
		var info unix.Siginfo
		var err error
		for {
			err = unix.Waitid(unix.P_PID, cmd.Process.Pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
			if !errors.Is(err, unix.EINTR) {
				break
			}
		}
		exited <- err
	}()
	go func() {
		var result runShutdown
		leader, output := exited, collected
		signalOwned := func(sig syscall.Signal) {
			var err error
			if cmd.SysProcAttr.Setpgid {
				err = syscall.Kill(-cmd.Process.Pid, sig)
			} else {
				// The terminal group can include the caller and sibling jobs.
				// Signal the leader here; adopted descendants are settled
				// individually after it exits, never via the shared group.
				err = cmd.Process.Signal(sig)
			}
			if !errors.Is(err, syscall.ESRCH) {
				result.err = errors.Join(result.err, err)
			}
		}
		stop := func(grace bool) {
			result.interrupted = true
			if grace {
				signalOwned(syscall.SIGTERM)
				// Do not let leader exit or stdout EOF skip descendant escalation.
				timer := time.NewTimer(runTerminationGrace)
				<-timer.C
			}
			// Ask before KILL, which closes the pipe for a process that ignored
			// TERM. An agent that closed it in time has stopped cleanly, and only
			// ktx is behind.
			ended := grace && output != nil && runOutputEnded(stdout)
			signalOwned(syscall.SIGKILL)
			if !ended {
				// Also detach inherited pipes held outside the group. Joining the
				// collector, rather than abandoning it, prevents evidence-close races.
				result.err = errors.Join(result.err, stdout.Close())
			}
			if leader != nil {
				result.err = errors.Join(result.err, <-leader)
			}
			if !cmd.SysProcAttr.Setpgid {
				result.err = errors.Join(result.err, reapRunDescendants(cmd.Process.Pid))
			}
			if ended {
				// The collector reaches the end of the pipe on its own. The limit
				// stops one that is still behind, which fails the collection.
				select {
				case <-output: //nolint:errcheck // executeRun already holds this error and reports it
				case <-time.After(runDrainLimit):
				}
				result.err = errors.Join(result.err, stdout.Close())
			}
			settled <- result
		}
		for leader != nil || output != nil {
			select {
			case <-ctx.Done():
				stop(true)
				return
			case err := <-leader:
				leader = nil
				if err != nil {
					result.err = err
					stop(false)
					return
				}
			case err := <-output:
				output = nil
				if err != nil {
					stop(false)
					return
				}
			}
		}
		settled <- result
	}()
	return func(err error) runShutdown {
		collected <- err
		return <-settled
	}
}

// runOutputEnded reports whether every process has closed the write end of the
// agent's stdout. Unread output can remain in the pipe.
func runOutputEnded(stdout io.Closer) bool {
	conn, ok := stdout.(syscall.Conn)
	if !ok {
		return false
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	ended := false
	err = raw.Control(func(fd uintptr) {
		// POLLHUP is reported without being requested.
		fds := []unix.PollFd{{Fd: int32(fd)}}
		for {
			_, err := unix.Poll(fds, 0)
			if !errors.Is(err, unix.EINTR) {
				ended = err == nil && fds[0].Revents&unix.POLLHUP != 0
				return
			}
		}
	})
	return err == nil && ended
}
