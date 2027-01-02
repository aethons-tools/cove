package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/condition"
)

// buildShutdownWait bounds how long serve waits for cancelled kit draft
// builds to stop before it exits.
const buildShutdownWait = 15 * time.Second

// startStepDieWait is how long a start step a signal stopped (startStep)
// leaves serve's handler to stop the builds, wait for the conditions flush
// and end the process.
const startStepDieWait = buildShutdownWait + condsShutdownWait + 5*time.Second

// shutdownSignals delivers SIGTERM and SIGINT, which serve handles
// (stopBuildsOnSignal). A SIGINT ignored when serve started (a shell's
// background job) stays ignored.
func shutdownSignals() <-chan os.Signal {
	c := make(chan os.Signal, 2)
	signal.Notify(c, shutdownSignalSet()...)
	return c
}

// shutdownSignalSet is SIGTERM, and SIGINT unless it was ignored when serve
// started.
func shutdownSignalSet() []os.Signal {
	sigs := []os.Signal{syscall.SIGTERM}
	if !signal.Ignored(os.Interrupt) {
		sigs = append(sigs, os.Interrupt)
	}
	return sigs
}

// startStep runs step, a long step of serve's start, under a context the
// shutdown signals cancel. A signal stops serve, not just the step: once
// step returns, startStep waits up to wait for serve's handler
// (stopBuildsOnSignal), which takes the same signal, to end the process,
// then calls die with the signal itself (dieBySignal in serve).
func startStep(step func(ctx context.Context), wait time.Duration, die func(os.Signal)) {
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, shutdownSignalSet()...)
	ctx, cancel := context.WithCancel(context.Background())
	var sig os.Signal
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		select {
		case sig = <-sigs:
			cancel()
		case <-ctx.Done():
		}
	}()
	step(ctx)
	cancel()
	<-watched
	signal.Stop(sigs)
	if sig == nil {
		return
	}
	time.Sleep(wait)
	die(sig)
}

// condsShutdownWait bounds how long serve waits for the conditions
// tracker's final flush; the flush bounds itself by
// condition.DefaultFlushTimeout.
const condsShutdownWait = condition.DefaultFlushTimeout + 2*time.Second

// stopBuildsOnSignal waits for a shutdown signal, then cancels serve's
// context (stop: the kit draft builds, each docker child interrupted, and the
// conditions tracker's Run) and waits up to buildShutdownWait for the builds
// to stop, then up to condsShutdownWait for flushed, closed once the
// tracker's final flush is done; a second signal ends the waits at once. It
// then calls die with the last signal (dieBySignal in serve). builds is nil
// without a launcher that builds, flushed nil without a tracker to wait for.
func stopBuildsOnSignal(sigs <-chan os.Signal, stop context.CancelFunc, builds *jam.KitDraftBuilds, flushed <-chan struct{}, log *slog.Logger, die func(os.Signal)) {
	sig := <-sigs
	stop()
	if builds != nil {
		log.Info("serve: stopping kit draft builds", "signal", sig.String())
		stopped := make(chan bool, 1)
		go func() { stopped <- builds.Wait(buildShutdownWait) }()
		select {
		case ok := <-stopped:
			if !ok {
				log.Warn("kit draft builds still running at shutdown", "waited", buildShutdownWait.String())
			}
		case sig = <-sigs:
			log.Warn("serve: second signal, not waiting for kit draft builds", "signal", sig.String())
			die(sig)
			return
		}
	}
	if flushed != nil {
		select {
		case <-flushed:
		case <-time.After(condsShutdownWait):
			log.Warn("conditions not flushed at shutdown", "waited", condsShutdownWait.String())
		case sig = <-sigs:
			log.Warn("serve: second signal, not waiting for the conditions flush", "signal", sig.String())
		}
	}
	die(sig)
}

// dieBySignal restores sig's default handling and raises it again, so serve
// ends killed by sig, as it did before it handled SIGINT and SIGTERM (a
// shell reports 130 or 143). The exit below runs only should the signal not
// kill the process.
func dieBySignal(sig os.Signal) {
	signal.Reset(sig)
	if s, ok := sig.(syscall.Signal); ok {
		_ = syscall.Kill(os.Getpid(), s)
		time.Sleep(5 * time.Second)
	}
	os.Exit(1)
}
