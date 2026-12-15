//go:build linux

package main

import (
	"os"
	"os/signal"
	"sync"
	"syscall"
)

// The reaper is process-wide. As the container's PID 1, huddle-shell is the
// parent of every orphan the shell leaves (a `nohup` job, a daemonized
// process), so it must wait for all of them or they stay zombies. It waits
// for any child and hands the shell's own status to whoever registered that
// pid; os/exec's Wait is never used, as the two would race for the status.
// Nothing else in this process may run a child through os/exec.
var reaper struct {
	once    sync.Once
	mu      sync.Mutex
	waiting map[int]chan syscall.WaitStatus
}

func startReaper() {
	reaper.once.Do(func() {
		reaper.waiting = map[int]chan syscall.WaitStatus{}
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGCHLD)
		go func() {
			for range ch {
				reapAll()
			}
		}()
	})
}

// startChild runs start (which forks one child and returns its pid) with the
// reaper locked, so the child cannot be reaped before it is registered, and
// returns a channel that receives its wait status.
func startChild(start func() (int, error)) (<-chan syscall.WaitStatus, error) {
	startReaper()
	reaper.mu.Lock()
	pid, err := start()
	if err != nil {
		reaper.mu.Unlock()
		return nil, err
	}
	ch := make(chan syscall.WaitStatus, 1)
	reaper.waiting[pid] = ch
	reaper.mu.Unlock()
	// A SIGCHLD that arrived while the lock was held is still queued in the
	// signal channel, but reap once here too in case it was coalesced.
	reapAll()
	return ch, nil
}

func reapAll() {
	reaper.mu.Lock()
	defer reaper.mu.Unlock()
	for {
		var ws syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &ws, syscall.WNOHANG, nil)
		if err == syscall.EINTR {
			continue
		}
		if pid <= 0 || err != nil {
			return
		}
		if ch, ok := reaper.waiting[pid]; ok {
			ch <- ws
			delete(reaper.waiting, pid)
		}
	}
}
