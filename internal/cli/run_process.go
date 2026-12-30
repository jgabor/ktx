package cli

import (
	"context"
	"os"
	"time"
)

// How long the agent gets to stop after a signal. Not a runtime or output-size
// limit.
const runTerminationGrace = time.Second

// ktx's own work after a signal, such as database writes, does not count
// against the agent's grace period. It has these limits instead, so that a
// stuck disk or a caller that stopped reading cannot keep ktx alive.
var (
	// runDrainLimit is how long ktx may take to forward and store output that
	// the agent wrote before it stopped.
	runDrainLimit = 10 * time.Second
	// runShutdownLimit is how long all of ktx may take, counted from the first
	// signal.
	runShutdownLimit = 30 * time.Second
)

type runShutdown struct {
	interrupted bool
	err         error
}

// limitRunShutdown ends the process when ktx is still running runShutdownLimit
// after ctx is canceled. A blocked database write cannot be interrupted, so
// returning is not an option then; what is committed stays readable, as after a
// crash. Later signals do not extend the limit. The caller calls finished once
// its cleanup is done.
func limitRunShutdown(ctx context.Context, report func()) (finished func()) {
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
		case <-done:
			return
		}
		select {
		case <-time.After(runShutdownLimit):
		case <-done:
			return
		}
		// stderr can be blocked too, so the exit does not depend on it.
		reported := make(chan struct{})
		go func() {
			defer close(reported)
			report()
		}()
		select {
		case <-reported:
		case <-time.After(time.Second):
		}
		os.Exit(ExitInternal)
	}()
	return func() { close(done) }
}
