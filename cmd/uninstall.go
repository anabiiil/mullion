package cmd

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"pm/internal/agent"
	"pm/internal/app"
	"pm/internal/autostart"
	"pm/internal/caddy"
	"pm/internal/console"
	"pm/internal/devserver"
	"pm/internal/elevate"
	"pm/internal/fcgi"
	"pm/internal/frankenphp"
	"pm/internal/hosts"
	"pm/internal/mailpit"
	"pm/internal/mongodb"
	"pm/internal/mssql"
	"pm/internal/mysql"
	"pm/internal/pmdir"
	"pm/internal/postgres"
	"pm/internal/proc"
	"pm/internal/redis"
	"pm/internal/shortcut"
)

var (
	uninstallYes      bool
	uninstallBackup   bool
	uninstallNoBackup bool
	uninstallPause    bool
)

var uninstallCmd = &cobra.Command{
	Use:   "uninstall",
	Short: "Remove Mullion completely (PHP, MySQL, PostgreSQL, MongoDB, Redis, Mail, phpMyAdmin, Composer, config)",
	Long: `Stops every service and removes everything Mullion put on this machine:
~/.mullion (PHP versions, MySQL/PostgreSQL/MongoDB/Redis and their databases,
Mail and its caught messages, phpMyAdmin, Composer), SQL Server (its container and data volume on macOS,
its MULLION instance on Windows), the hosts-file entries, the PATH entries, the
trusted root certificate, and the autostart registration.

Your project folders are NOT touched — Mullion only ever links to them.

Before deleting, it offers to export every installed database server's
data (MySQL, PostgreSQL, MongoDB, SQL Server, Redis) to a timestamped backup folder next
to ~/.mullion.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		err := runUninstall()
		if uninstallPause {
			if err != nil {
				fmt.Fprintln(os.Stderr, "\nError:", err)
			}
			fmt.Print("\nPress Enter to close this window...")
			_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
			if err != nil {
				os.Exit(1)
			}
		}
		return err
	},
}

func runUninstall() error {
	a := mustApp()

	// Decisions are made here, before any elevation, so the questions are
	// asked exactly once.
	if !uninstallYes {
		if !console.Interactive() {
			return fmt.Errorf("refusing to uninstall without confirmation; pass --yes")
		}
		fmt.Println("This removes Mullion completely: PHP versions, MySQL/PostgreSQL/MongoDB/SQL Server")
		fmt.Println("AND their databases, phpMyAdmin, Composer, hosts entries, PATH entries,")
		fmt.Println("and autostart.")
		fmt.Println("Your project folders are NOT touched.")
		if !askYesNo("Continue?", false) {
			fmt.Println("Aborted — nothing was removed.")
			return nil
		}
	}

	hasAnyData := engineHasData(a, "mysql") || engineHasData(a, "postgres") || engineHasData(a, "mongo") || engineHasData(a, "mssql")

	wantBackup := uninstallBackup
	if !uninstallBackup && !uninstallNoBackup {
		wantBackup = false
		if hasAnyData && console.Interactive() {
			wantBackup = askYesNo("Export your databases to a backup folder first?", true)
		}
	}

	// One elevation for the whole removal (hosts file, system PATH,
	// possibly elevated service processes). Fire-and-forget: the child
	// kills every Mullion process, so this parent must be gone by then —
	// waiting would mean getting killed mid-wait or keeping
	// bin\mullion.exe locked forever.
	if !elevate.IsElevated() && console.Interactive() {
		if exe, err := os.Executable(); err == nil {
			args := []string{"uninstall", "--yes", "--pause"}
			if wantBackup {
				args = append(args, "--backup")
			} else {
				args = append(args, "--no-backup")
			}
			fmt.Println("Uninstall needs administrator rights — please accept the UAC prompt.")
			if err := elevate.RelaunchAsync(exe, args...); err != nil {
				return err
			}
			fmt.Println("Uninstall is continuing in the elevated window.")
			return nil
		}
	}

	return doUninstall(a, wantBackup)
}

func doUninstall(a *app.App, wantBackup bool) error {
	// 1. Database backups — a failed backup aborts the uninstall rather
	// than deleting data the user asked to keep.
	if wantBackup {
		for _, engine := range []string{"mysql", "postgres", "mongo", "mssql"} {
			if !engineHasData(a, engine) {
				continue
			}
			// Port 3306 answering while no Mullion mysqld runs means
			// another server owns it — dumping would export THEIR data.
			// Offer to stop it (via its manager) so Mullion's own data
			// gets backed up. (PostgreSQL/MongoDB have no equivalent: a
			// foreign server on 5432/27017 would already have kept
			// Mullion's own engine from starting at all.)
			if engine == "mysql" && mysql.Running() && len(processesUnder(a.Paths.Home, pmdir.ExeName("mysqld"))) == 0 {
				if !reclaimMysqlPort(a, false) {
					return fmt.Errorf("another MySQL server is on port %d — stop it and re-run, or pass --no-backup", mysql.Port)
				}
			}
			fmt.Printf("Backing up %s...\n", engineLabel(engine))
			dir, err := a.BackupEngine(context.Background(), engine)
			if err != nil {
				return fmt.Errorf("%s backup failed: %w (re-run with --no-backup to skip)", engineLabel(engine), err)
			}
			fmt.Println("Backup saved:", dir)
		}
		// Redis: its dump.rdb (cmd/backups.go's engineHasData predates it).
		if a.State.Config.Redis != "" {
			if _, err := os.Stat(redis.DumpFile(a.Paths)); err == nil || redis.Owned(a.Paths) {
				fmt.Println("Backing up Redis...")
				dir, err := a.BackupEngine(context.Background(), "redis")
				if err != nil {
					return fmt.Errorf("Redis backup failed: %w (re-run with --no-backup to skip)", err)
				}
				fmt.Println("Backup saved:", dir)
			}
		}
	}

	// 2. Stop everything — but ONLY Mullion's own processes: killing by
	// image name would take down Laragon's/XAMPP's servers too. Scope
	// strictly to executables living under ~/.mullion.
	fmt.Println("Stopping services...")
	_ = caddy.Stop(a.Paths)
	_ = fcgi.StopAll(a.Paths)
	devserver.StopAll(a.Paths)
	frankenphp.StopAll(a.Paths)
	// A share's gate may run from a mullion outside ~/.mullion, so the
	// sweep below wouldn't find it; its cloudflared goes with it.
	a.StopAllShares()
	agent.Stop(a.Paths)
	if v := a.State.Config.MySQL; v != "" && len(processesUnder(a.Paths.Home, pmdir.ExeName("mysqld"))) > 0 {
		_ = mysql.Stop(a.Paths, v)
	}
	if v := a.State.Config.Postgres; v != "" {
		_ = postgres.Stop(a.Paths, v)
	}
	if v := a.State.Config.Mongo; v != "" {
		_ = mongodb.Stop(a.Paths, v)
	}
	if a.State.Config.Mailpit != "" {
		_ = mailpit.Stop(a.Paths)
	}
	if a.State.Config.Redis != "" {
		_ = redis.Stop(a.Paths)
	}
	// SQL Server lives outside ~/.mullion (a Docker container + volume
	// on macOS, a Windows instance), so deleting the folder won't remove
	// it. Remove it now, while its helper files under ~/.mullion still
	// exist. Not fatal: the rest of the uninstall goes on.
	if a.State.Config.MSSQL != "" {
		fmt.Println("Removing SQL Server...")
		if err := uninstallMSSQLAll(context.Background(), a.Paths); err != nil {
			fmt.Println("note: could not remove SQL Server -", err)
			fmt.Println("  " + mssqlLeftoverHint())
		}
	}
	for _, pid := range processesUnder(a.Paths.Home, "") {
		// Never kill ourselves — this very process may run from the
		// installed bin directory.
		if pid == os.Getpid() {
			continue
		}
		killProcess(pid)
	}

	// 3. Hosts entries, trust store, autostart, PATH.
	if err := hosts.Sync(nil); err != nil {
		fmt.Println("note: could not clean the hosts file -", err)
	}
	if _, err := os.Stat(a.Paths.CaddyExe()); err == nil {
		if out, err := proc.Quiet(a.Paths.CaddyExe(), "untrust").CombinedOutput(); err != nil {
			fmt.Println("note: could not remove the root certificate -", strings.TrimSpace(string(out)))
		}
	}
	if err := autostart.Disable(); err != nil {
		fmt.Println("note:", err)
	}
	dirs := []string{a.Paths.BinDir(), a.Paths.CurrentPhp()}
	if err := app.RemovePathEntries("User", dirs...); err != nil {
		fmt.Println("note:", err)
	}
	if elevate.IsElevated() {
		if err := app.RemovePathEntries("Machine", dirs...); err != nil {
			fmt.Println("note:", err)
		}
	}

	if err := shortcut.RemoveDesktop(); err != nil {
		fmt.Println("note:", err)
	}

	// 4. Delete ~/.mullion. Everything except bin/ goes right now; bin
	// holds the running mullion.exe (this process, and possibly the
	// non-elevated window that spawned us), so a detached helper waits
	// until every Mullion process has actually exited before removing
	// the remainder — a fixed sleep loses that race.
	fmt.Println("Removing", a.Paths.Home, "...")
	if entries, err := os.ReadDir(a.Paths.Home); err == nil {
		for _, e := range entries {
			if strings.EqualFold(e.Name(), "bin") {
				continue
			}
			if err := os.RemoveAll(filepath.Join(a.Paths.Home, e.Name())); err != nil {
				fmt.Println("note: could not remove", e.Name(), "-", err)
			}
		}
	}

	exe, _ := os.Executable()
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	if !strings.HasPrefix(strings.ToLower(exe), strings.ToLower(a.Paths.Home)+string(os.PathSeparator)) {
		if err := os.RemoveAll(a.Paths.Home); err != nil {
			return err
		}
	} else {
		if err := scheduleHomeRemoval(a.Paths.Home); err != nil {
			return err
		}
		fmt.Println("(the bin folder removes itself moments after the last Mullion window closes)")
	}

	fmt.Println("\nMullion has been removed. Your project folders were not touched.")
	return nil
}

func askYesNo(question string, def bool) bool {
	hint := "[y/N]"
	if def {
		hint = "[Y/n]"
	}
	// Drop keystrokes queued during long steps — they are not an answer.
	console.FlushInput()
	fmt.Printf("%s %s ", question, hint)
	answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	answer = strings.ToLower(strings.TrimSpace(answer))
	if answer == "" {
		return def
	}
	return answer == "y" || answer == "yes"
}

func init() {
	uninstallCmd.Flags().BoolVar(&uninstallYes, "yes", false, "do not ask for confirmation")
	uninstallCmd.Flags().BoolVar(&uninstallBackup, "backup", false, "export databases before removing")
	uninstallCmd.Flags().BoolVar(&uninstallNoBackup, "no-backup", false, "skip the database backup")
	uninstallCmd.Flags().BoolVar(&uninstallPause, "pause", false, "wait for Enter before exiting (used by the elevated relaunch)")
	_ = uninstallCmd.Flags().MarkHidden("pause")
	rootCmd.AddCommand(uninstallCmd)
}

// uninstallMSSQLAll removes SQL Server and its data — a seam so tests
// never run docker or Windows setup.
var uninstallMSSQLAll = func(ctx context.Context, paths pmdir.Paths) error {
	return mssql.Uninstall(ctx, paths, true)
}

// mssqlLeftoverHint says how to finish removing SQL Server by hand.
func mssqlLeftoverHint() string {
	if runtime.GOOS == "windows" {
		return "remove \"SQL Server 2025 (" + mssql.InstanceName + ")\" from Settings > Apps"
	}
	return "remove it with: docker rm -f " + mssql.ContainerName + " && docker volume rm " + mssql.VolumeName
}
