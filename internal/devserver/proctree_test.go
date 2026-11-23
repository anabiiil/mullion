//go:build !windows

package devserver

import (
	"fmt"
	"net"
	"os/exec"
	"slices"
	"testing"
	"time"

	"pm/internal/proc"
)

// pnpm runs a script's shell in a process group of its own, so the dev
// server (Nuxt, Vite…) is not in the group Mullion started. Its port
// must still be found, and stopping must still take it down.
func TestTreeAcrossProcessGroups(t *testing.T) {
	if _, err := exec.LookPath("perl"); err != nil {
		t.Skip("needs perl")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	// sh (the group leader Mullion starts) → perl, which moves into its
	// own process group and then listens.
	server := fmt.Sprintf(`perl -MIO::Socket::INET -e 'setpgrp(0,0); my $s = IO::Socket::INET->new(LocalAddr=>"127.0.0.1", LocalPort=>%d, Listen=>5, ReuseAddr=>1) or die; sleep 600'`, port)
	cmd := exec.Command("sh", "-c", server+" & wait")
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	go cmd.Wait()
	t.Cleanup(func() { killTree(pid) })

	deadline := time.Now().Add(10 * time.Second)
	var ports []int
	for time.Now().Before(deadline) {
		if ports = listeningPorts(pid); slices.Contains(ports, port) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !slices.Contains(ports, port) {
		t.Fatalf("listeningPorts(%d) = %v, want it to include %d (server in its own process group)", pid, ports, port)
	}

	server2 := descendants(pid)
	if len(server2) == 0 {
		t.Fatal("descendants found nothing under the shell")
	}
	killTree(pid)
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && portListening(port) {
		time.Sleep(100 * time.Millisecond)
	}
	if portListening(port) {
		t.Fatalf("port %d still listening after killTree: the server in its own group (pids %v) survived", port, server2)
	}
}

func TestParsePSTree(t *testing.T) {
	out := []byte(" 10  1\n 11 10\n 12 11\n 20  1\n 13 12\nbad line\n")
	got := treeFromPS(out, 10)
	slices.Sort(got)
	want := []int{11, 12, 13}
	if !slices.Equal(got, want) {
		t.Fatalf("treeFromPS = %v, want %v", got, want)
	}
	if got := treeFromPS(out, 99); len(got) != 0 {
		t.Fatalf("unknown root: got %v", got)
	}
}
