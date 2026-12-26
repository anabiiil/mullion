// Package devserver keeps one managed `npm run dev` per linked frontend
// site: started on demand, detached, logged, its actual listening port
// detected and handed to Caddy's reverse proxy — so opening
// https://myapp.test just works without the user thinking about it.
package devserver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"pm/internal/caddy"
	"pm/internal/config"
	"pm/internal/nodever"
	"pm/internal/pmdir"
	"pm/internal/proc"
)

func pidFile(paths pmdir.Paths, site string) string {
	return filepath.Join(paths.PidsDir(), "dev-"+site+".pid")
}
func portFile(paths pmdir.Paths, site string) string {
	return filepath.Join(paths.PidsDir(), "dev-"+site+".port")
}
func logFilePath(paths pmdir.Paths, site string) string {
	return filepath.Join(paths.LogsDir(), "dev-"+site+".log")
}

// Running reports the dev server's live port (0 when not running).
func Running(paths pmdir.Paths, site string) int {
	pid := readInt(pidFile(paths, site))
	port := readInt(portFile(paths, site))
	if pid > 0 && port > 0 && processAlive(pid) && portListening(port) {
		return port
	}
	return 0
}

// Ensure starts the site's dev server if needed and returns the port
// Caddy should proxy to.
func Ensure(paths pmdir.Paths, site config.Site, host, nodeDir string) (int, error) {
	port, err := ensure(paths, site, host, nodeDir)
	if err != nil {
		// Callers only print this to the agent's stdout, and the UI shows
		// the log tail — so the reason itself must land in the log.
		reason := strings.SplitN(err.Error(), "\n", 2)[0]
		reason = strings.TrimSuffix(reason, " — last log lines:")
		if f, ferr := os.OpenFile(logFilePath(paths, site.Name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); ferr == nil {
			fmt.Fprintf(f, "---- %s: mullion: %s ----\n", time.Now().Format(time.RFC3339), reason)
			f.Close()
		}
	}
	return port, err
}

func ensure(paths pmdir.Paths, site config.Site, host, nodeDir string) (int, error) {
	if port := Running(paths, site.Name); port > 0 {
		return port, nil
	}
	Stop(paths, site.Name) // clear any half-dead leftover

	pm, script, err := detectRunner(site.Path)
	if err != nil {
		return 0, err
	}
	pmErr := ensurePM(nodeDir, pm)
	if pmErr != nil && !canRunWithNpm(site.Path) {
		return 0, pmErr
	}

	logFile, err := os.OpenFile(logFilePath(paths, site.Name),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return 0, err
	}
	defer logFile.Close()
	fmt.Fprintf(logFile, "\n---- %s: mullion starting `%s run %s` (node %s) ----\n",
		time.Now().Format(time.RFC3339), pm, script, filepath.Base(nodeDir))

	env := append(os.Environ(),
		"PATH="+nodever.BinDir(nodeDir)+string(os.PathListSeparator)+os.Getenv("PATH"),
		"PORT="+strconv.Itoa(site.DevPort),
		"BROWSER=none",
		// Dev servers block unknown Host headers (DNS-rebinding
		// protection); let our .test host through. The leading dot is
		// Vite's "this host and every subdomain" form, so the site's
		// aliases (api.<host>, *.<host>) pass too. Vite <8 reads this
		// variable as ONE host (8+ splits on commas) — a single entry
		// works on both.
		"__VITE_ADDITIONAL_SERVER_ALLOWED_HOSTS=."+host,
		"DANGEROUSLY_DISABLE_HOST_CHECK=true",
		// yarn/pnpm run through corepack, which may download the
		// package manager first — never let it wait on a [Y/n] prompt
		// nobody can see.
		"COREPACK_ENABLE_DOWNLOAD_PROMPT=0",
	)
	// Let server-side code in the dev server (SSR, a Nitro/Vite proxy
	// rule) trust Caddy's local CA when it calls another https://*.test
	// site — without this, that self-signed chain fails verification.
	// Never force NODE_TLS_REJECT_UNAUTHORIZED=0 instead: that disables
	// TLS verification globally rather than trusting just this one CA.
	if os.Getenv("NODE_EXTRA_CA_CERTS") == "" {
		if _, err := os.Stat(caddy.RootCertPath()); err == nil {
			env = append(env, "NODE_EXTRA_CA_CERTS="+caddy.RootCertPath())
		}
	}

	// A fresh clone has no node_modules — installing for the user is
	// what "the link just opens" means.
	if _, statErr := os.Stat(filepath.Join(site.Path, "node_modules")); statErr != nil {
		fmt.Printf("Installing %s dependencies (%s install)...\n", site.Name, pm)
		install := proc.Quiet(nodever.Tool(nodeDir, pm), "install")
		install.Dir = site.Path
		install.Env = env
		install.Stdout = os.Stdout
		install.Stderr = os.Stderr
		if err := install.Run(); err != nil {
			return 0, fmt.Errorf("%s install failed in %s: %w", pm, site.Path, err)
		}
	}

	// yarn/pnpm come from corepack, which fetches the package manager on
	// first use: run `<pm> --version` once up front so a download or
	// version problem lands in the log as a clear message, instead of a
	// dev server that dies before printing anything.
	if pmErr != nil {
		fmt.Fprintf(logFile, "mullion: %v — running the script with npm instead\n", pmErr)
		pm = "npm"
	}
	if pm != "npm" {
		if err := preflightPM(nodeDir, pm, site.Path, env, logFile); err != nil {
			// The dependencies are already installed, and running a
			// package.json script doesn't need yarn/pnpm themselves:
			// npm runs it the same way. Only Yarn PnP (no node_modules)
			// truly needs yarn.
			if !canRunWithNpm(site.Path) {
				return 0, fmt.Errorf("%s for %s: %w — last log lines:\n%s(full log: %s)", pm, site.Name, err,
					logTail(logFilePath(paths, site.Name)), logFilePath(paths, site.Name))
			}
			fmt.Fprintf(logFile, "mullion: %v — running the script with npm instead\n", err)
			pm = "npm"
		}
	}

	cmd := proc.Quiet(nodever.Tool(nodeDir, pm), "run", script)
	cmd.Dir = site.Path
	cmd.Env = env
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	// An invisible console, not none: under DETACHED_PROCESS (proc.Detach)
	// npm's cmd.exe and every console program it starts (vite, ncp…)
	// would each pop a NEW visible console window on Windows.
	proc.DetachHiddenConsole(cmd)
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("starting `%s run %s` for %s: %w", pm, script, site.Name, err)
	}
	pid := cmd.Process.Pid
	// Reap it in the background and record how it ended: a dev server
	// that dies without a word otherwise leaves only the header line.
	logPath := logFilePath(paths, site.Name)
	go func() {
		err := cmd.Wait()
		how := "exited (status 0)"
		if err != nil {
			how = err.Error()
		}
		if f, ferr := os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND, 0o644); ferr == nil {
			fmt.Fprintf(f, "---- %s: `%s run %s` %s ----\n", time.Now().Format(time.RFC3339), pm, script, how)
			f.Close()
		}
	}()
	if err := os.WriteFile(pidFile(paths, site.Name), []byte(strconv.Itoa(pid)), 0o644); err != nil {
		return 0, err
	}

	fmt.Printf("Starting %s's dev server (`%s run %s`)...\n", site.Name, pm, script)
	// Wait for it to open a port — first boots (bundling) can be slow.
	deadline := time.Now().Add(120 * time.Second)
	for time.Now().Before(deadline) {
		if !processAlive(pid) {
			return 0, fmt.Errorf("the dev server for %s exited — last log lines:\n%s(full log: %s)",
				site.Name, logTail(logFilePath(paths, site.Name)), logFilePath(paths, site.Name))
		}
		if port := pickPort(listeningPorts(pid), site.DevPort); port > 0 {
			_ = os.WriteFile(portFile(paths, site.Name), []byte(strconv.Itoa(port)), 0o644)
			fmt.Printf("%s's dev server is up on localhost:%d\n", site.Name, port)
			return port, nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	return 0, fmt.Errorf("the dev server for %s did not open a port within 2 minutes (see %s)",
		site.Name, logFilePath(paths, site.Name))
}

// pickPort chooses the port to proxy to among a process's listeners:
// the assigned one when honored, otherwise the lowest real one
// (skipping the debug inspector).
func pickPort(ports []int, assigned int) int {
	best := 0
	for _, p := range ports {
		if p == assigned {
			return p
		}
		if p == 9229 || p == 9230 { // node inspector
			continue
		}
		if best == 0 || p < best {
			best = p
		}
	}
	return best
}

// Stop terminates one site's dev server (no-op when not running).
func Stop(paths pmdir.Paths, site string) {
	if pid := readInt(pidFile(paths, site)); pid > 0 {
		killTree(pid)
	}
	_ = os.Remove(pidFile(paths, site))
	_ = os.Remove(portFile(paths, site))
}

// StopAll terminates every managed dev server.
func StopAll(paths pmdir.Paths) {
	entries, err := os.ReadDir(paths.PidsDir())
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, "dev-") && strings.HasSuffix(name, ".pid") {
			Stop(paths, strings.TrimSuffix(strings.TrimPrefix(name, "dev-"), ".pid"))
		}
	}
}

// detectRunner picks the package manager (from the lockfile) and the
// script to run (dev, serve, or start).
func detectRunner(dir string) (pm, script string, err error) {
	data, err := ReadPackageJSON(dir)
	if err != nil {
		return "", "", err
	}
	pm, script, _, err = Runner(dir, data)
	return pm, script, err
}

// ReadPackageJSON reads a project's package.json: a regular file (a link
// is followed, as it always was), at most 1 MB (it comes from a
// repository). `mullion up` shows what it reads here.
func ReadPackageJSON(dir string) ([]byte, error) {
	path := filepath.Join(dir, "package.json")
	if st, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("%s has no package.json", dir)
	} else if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("package.json in %s is not a regular file", dir)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 1<<20 {
		return nil, fmt.Errorf("package.json in %s is larger than 1 MB", dir)
	}
	return data, nil
}

// Script is one package.json script `<pm> run` runs.
type Script struct{ Name, Text string }

// Runner is what Ensure runs for a project, from its package.json
// content: the package manager (by lockfile), the script name (dev,
// serve or start) and every script `<pm> run` runs for it, in order
// (pre<name>, <name>, post<name>), so `mullion up` can show them.
func Runner(dir string, packageJSON []byte) (pm, script string, chain []Script, err error) {
	pm = "npm"
	if _, e := os.Stat(filepath.Join(dir, "pnpm-lock.yaml")); e == nil {
		pm = "pnpm"
	} else if _, e := os.Stat(filepath.Join(dir, "yarn.lock")); e == nil {
		pm = "yarn"
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if err := json.Unmarshal(packageJSON, &pkg); err != nil {
		return "", "", nil, fmt.Errorf("parsing package.json in %s: %w", dir, err)
	}
	for _, s := range []string{"dev", "serve", "start"} {
		if _, ok := pkg.Scripts[s]; ok {
			for _, n := range []string{"pre" + s, s, "post" + s} {
				if t, ok := pkg.Scripts[n]; ok {
					chain = append(chain, Script{Name: n, Text: t})
				}
			}
			return pm, s, chain, nil
		}
	}
	return "", "", nil, fmt.Errorf("package.json in %s has no dev, serve, or start script", dir)
}

// AssignPort returns a stable free dev port not used by other sites.
func AssignPort(sites []config.Site) int {
	used := map[int]bool{}
	for _, s := range sites {
		if s.DevPort > 0 {
			used[s.DevPort] = true
		}
	}
	for p := 42001; ; p++ {
		if !used[p] {
			return p
		}
	}
}

func readInt(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return 0
	}
	return n
}

func logTail(path string) string {
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > 8 {
		lines = lines[len(lines)-8:]
	}
	return "  " + strings.Join(lines, "\n  ") + "\n"
}

// portListening probes both loopback families — dev servers often bind
// only ::1 (Node resolves "localhost" to IPv6 first on macOS).
func portListening(port int) bool {
	for _, host := range []string{"127.0.0.1", "[::1]"} {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", host, port), 500*time.Millisecond)
		if err == nil {
			conn.Close()
			return true
		}
	}
	return false
}

// preflightPM runs `<pm> --version` in the project (so corepack resolves
// the version the project pins), logging what it says, with a time limit.
func preflightPM(nodeDir, pm, dir string, env []string, log *os.File) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, nodever.Tool(nodeDir, pm), "--version")
	proc.HideConsole(c)
	// On Windows the kill only reaches the .cmd's cmd.exe; node keeps
	// the output pipe open, and without this the wait never returns.
	c.WaitDelay = 5 * time.Second
	c.Dir = dir
	c.Env = env
	out, err := c.CombinedOutput()
	fmt.Fprintf(log, "%s --version: %s\n", pm, strings.TrimSpace(string(out)))
	if ctx.Err() != nil {
		return fmt.Errorf("`%s --version` didn't answer within a minute (corepack may be stuck downloading %s — check your network or proxy)", pm, pm)
	}
	if err != nil {
		return fmt.Errorf("`%s --version` failed: %v", pm, err)
	}
	return nil
}

// canRunWithNpm: the project's dependencies are installed into
// node_modules (not Yarn Plug'n'Play), so `npm run` can run its scripts.
func canRunWithNpm(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, ".pnp.cjs")); err == nil {
		return false
	}
	st, err := os.Stat(filepath.Join(dir, "node_modules", ".bin"))
	return err == nil && st.IsDir()
}

// ensurePM makes the project's package manager runnable: pnpm/yarn ship
// as corepack shims that only exist after `corepack enable`.
func ensurePM(nodeDir, pm string) error {
	if pm == "npm" {
		return nil
	}
	if _, err := os.Stat(nodever.Tool(nodeDir, pm)); err == nil {
		return nil
	}
	enable := proc.Quiet(nodever.Tool(nodeDir, "corepack"), "enable")
	enable.Env = append(os.Environ(),
		"PATH="+nodever.BinDir(nodeDir)+string(os.PathListSeparator)+os.Getenv("PATH"))
	if out, err := enable.CombinedOutput(); err != nil {
		return fmt.Errorf("this project uses %s, and `corepack enable` failed: %v: %s", pm, err, out)
	}
	return nil
}

// RunBuild produces the project's production build (`npm run build`,
// pnpm/yarn detected from the lockfile) with the right Node version —
// installing dependencies first when needed. Output is appended to the
// build log; err carries its tail on failure.
func RunBuild(paths pmdir.Paths, dir, nodeDir string) error {
	pm := "npm"
	if _, e := os.Stat(filepath.Join(dir, "pnpm-lock.yaml")); e == nil {
		pm = "pnpm"
	} else if _, e := os.Stat(filepath.Join(dir, "yarn.lock")); e == nil {
		pm = "yarn"
	}
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return fmt.Errorf("%s has no package.json", dir)
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return fmt.Errorf("parsing package.json in %s: %w", dir, err)
	}
	if _, ok := pkg.Scripts["build"]; !ok {
		return fmt.Errorf("package.json in %s has no build script", dir)
	}
	if err := ensurePM(nodeDir, pm); err != nil {
		return err
	}

	logPath := filepath.Join(paths.LogsDir(), "build-"+filepath.Base(dir)+".log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer logFile.Close()
	fmt.Fprintf(logFile, "\n---- %s: mullion running `%s run build` (node %s) ----\n",
		time.Now().Format(time.RFC3339), pm, filepath.Base(nodeDir))

	env := append(os.Environ(),
		"PATH="+nodever.BinDir(nodeDir)+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, statErr := os.Stat(filepath.Join(dir, "node_modules")); statErr != nil {
		fmt.Printf("Installing dependencies (%s install)...\n", pm)
		install := proc.Quiet(nodever.Tool(nodeDir, pm), "install")
		install.Dir = dir
		install.Env = env
		install.Stdout = logFile
		install.Stderr = logFile
		if err := install.Run(); err != nil {
			return fmt.Errorf("%s install failed:\n%s(full log: %s)", pm, logTail(logPath), logPath)
		}
	}

	fmt.Printf("Building the project (%s run build, node %s)...\n", pm, filepath.Base(nodeDir))
	build := proc.Quiet(nodever.Tool(nodeDir, pm), "run", "build")
	build.Dir = dir
	build.Env = env
	build.Stdout = logFile
	build.Stderr = logFile
	if err := build.Run(); err != nil {
		return fmt.Errorf("the build failed:\n%s(full log: %s)", logTail(logPath), logPath)
	}
	return nil
}

// LogTail returns the last lines of a site's dev-server log (for
// surfacing failures in the panel).
func LogTail(paths pmdir.Paths, site string) string {
	return logTail(logFilePath(paths, site))
}
