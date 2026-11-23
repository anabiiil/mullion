//go:build !windows

package devserver

import (
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

func processAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

// killTree terminates the dev server's whole tree. proc.Detach uses
// Setsid, so the leader's pid doubles as its process group id, but some
// package managers (pnpm) run the script in a process group of their
// own: every group found among the descendants is signalled too.
func killTree(pid int) {
	groups := map[int]bool{}
	for _, d := range descendants(pid) {
		if g, err := syscall.Getpgid(d); err == nil && g != pid {
			groups[g] = true
		}
	}
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
		_ = syscall.Kill(pid, syscall.SIGTERM)
	}
	for g := range groups {
		_ = syscall.Kill(-g, syscall.SIGTERM)
	}
}

// descendants lists every process below pid, following parent ids
// (not process groups, which a child may leave).
func descendants(pid int) []int {
	out, err := exec.Command("ps", "-A", "-o", "pid=,ppid=").Output()
	if err != nil {
		return nil
	}
	return treeFromPS(out, pid)
}

// treeFromPS walks `ps -o pid=,ppid=` output down from root.
func treeFromPS(out []byte, root int) []int {
	children := map[int][]int{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		p, err1 := strconv.Atoi(f[0])
		pp, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil {
			continue
		}
		children[pp] = append(children[pp], p)
	}
	var tree []int
	seen := map[int]bool{root: true}
	queue := []int{root}
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		for _, c := range children[p] {
			if !seen[c] {
				seen[c] = true
				tree = append(tree, c)
				queue = append(queue, c)
			}
		}
	}
	return tree
}

// listeningPorts lists the TCP ports the dev server's tree is listening on.
func listeningPorts(pid int) []int {
	// The leader and every descendant: the server may sit in a process
	// group of its own (pnpm), so selecting by group (-g) would miss it.
	pids := []string{strconv.Itoa(pid)}
	for _, d := range descendants(pid) {
		pids = append(pids, strconv.Itoa(d))
	}
	out, err := exec.Command("lsof", "-p", strings.Join(pids, ","),
		"-aPn", "-iTCP", "-sTCP:LISTEN", "-Fn").Output()
	// lsof exits 1 when some of the pids have no listening socket, while
	// still printing the ones it found.
	if err != nil && len(out) == 0 {
		return nil
	}
	seen := map[int]bool{}
	var ports []int
	for _, line := range strings.Split(string(out), "\n") {
		// lines look like: n*:5173 or n127.0.0.1:5173
		if !strings.HasPrefix(line, "n") {
			continue
		}
		i := strings.LastIndex(line, ":")
		if i < 0 {
			continue
		}
		port, err := strconv.Atoi(strings.TrimSpace(line[i+1:]))
		if err != nil || port <= 0 || seen[port] {
			continue
		}
		seen[port] = true
		ports = append(ports, port)
	}
	return ports
}
