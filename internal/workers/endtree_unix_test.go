//go:build !windows

package workers

import (
	"testing"
	"time"
)

// EndTree returns only when the whole group is gone, also a child that
// ignores SIGTERM (it gets SIGKILL after the grace period).
func TestEndTreeWaitsForTheGroup(t *testing.T) {
	cmd := ShellCommand(`trap "" TERM; sleep 30 & sleep 30; wait`)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go cmd.Wait() // reaps the leader, as the command runner does
	time.Sleep(200 * time.Millisecond)
	pid := cmd.Process.Pid
	start := time.Now()
	endTree(pid, 300*time.Millisecond)
	if groupAlive(pid) {
		t.Fatal("the group outlived EndTree")
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("took %s", time.Since(start))
	}
}
