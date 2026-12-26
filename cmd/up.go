package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"unicode"

	"github.com/spf13/cobra"

	"pm/internal/app"
	"pm/internal/console"
	"pm/internal/projectfile"
	"pm/internal/term"
)

var (
	upYes, upDryRun, upSkipSetup, upForceSetup bool
	upName                                     string
	initForce                                  bool
)

// The steps of `up` that load, plan, run and ask: variables so tests
// never touch the machine or wait for a keyboard.
var (
	upNewApp = app.New
	upPlan   = func(a *app.App, dir string, opt app.UpOptions) (*app.UpPlan, error) { return a.PlanUp(dir, opt) }
	upRun    = func(ctx context.Context, a *app.App, p *app.UpPlan, out io.Writer) error {
		return a.RunUp(ctx, p, out, nil)
	}
	upInteractive = console.Interactive
	upAsk         = askYesNo
)

var upCmd = &cobra.Command{
	Use:   "up",
	Short: "Set this project up as its mullion.yml says (asks first)",
	Long: `Reads the project's mullion.yml (in this folder or a parent), compares it
with this machine, prints the plan — every command the file would run, in
full — asks once, then applies it: installs the PHP and Node versions,
links the site (or updates it), installs and starts the database and the
services, creates .env from .env.example, runs the setup commands, then
starts the server and the workers.

Nothing in the file runs before you approve it. The setup commands run
once per list: a changed list is shown and asked for again. Running up
again with nothing to do changes nothing.

Without a terminal, --yes is required (it is your consent to run the
file's commands).`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runUp(cmd.Context(), cmd.OutOrStdout())
	},
}

func runUp(ctx context.Context, out io.Writer) error {
	if ctx == nil {
		ctx = context.Background()
	}
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	dir, err := app.FindProjectDir(wd)
	if errors.Is(err, projectfile.ErrNotFound) {
		return errors.New("no mullion.yml here or in a parent folder — write one for a linked site with `mullion init`")
	}
	if err != nil {
		return err
	}
	a, err := upNewApp()
	if err != nil {
		return err
	}
	plan, err := upPlan(a, dir, app.UpOptions{Name: upName, SkipSetup: upSkipSetup, ForceSetup: upForceSetup})
	if err != nil {
		return err
	}
	if plan.Empty() {
		printUpNotes(out, plan)
		fmt.Fprintf(out, "Nothing to do — %s matches %s.\n", plan.Site, plan.File)
		return nil
	}
	printUpPlan(out, plan)
	if upDryRun {
		return nil
	}
	if !upYes {
		if !upInteractive() {
			return errors.New("there is no terminal to ask in: read the plan above and run `mullion up --yes` to apply it")
		}
		if !upAsk("Apply this plan?", false) {
			fmt.Fprintln(out, "Nothing was changed.")
			return nil
		}
	}
	// Ctrl+C, a closed terminal window (SIGHUP) or a SIGTERM stops the run
	// and the setup command it is in (which runs in its own process group,
	// so the terminal's signal doesn't reach it), and waits for it to end.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	for {
		err := upRun(ctx, a, plan, out)
		var changed *app.PlanChangedError
		if !errors.As(err, &changed) {
			if err != nil {
				return err
			}
			break
		}
		// Something changed between the question and the start: the new
		// plan is shown and asked for again.
		plan = changed.Plan
		if plan.Empty() {
			printUpNotes(out, plan)
			fmt.Fprintf(out, "Nothing to do any more — %s matches %s.\n", plan.Site, plan.File)
			return nil
		}
		fmt.Fprintln(out, "The plan changed since it was shown (the file or this machine changed). The new plan:")
		printUpPlan(out, plan)
		if upYes || !upInteractive() {
			return errors.New("the plan changed since it was approved — run `mullion up` again to review it")
		}
		if !upAsk("Apply this plan?", false) {
			fmt.Fprintln(out, "Nothing more was changed.")
			return nil
		}
	}
	fmt.Fprintln(out, term.Green("✓ "+plan.Site+" is set up as "+plan.File+" says."))
	return nil
}

// printUpPlan prints the plan: the steps, then every command from the
// file in full (never shortened: a long run of spaces can't hide its end
// behind the terminal's edge, it wraps), then the notes.
func printUpPlan(out io.Writer, p *app.UpPlan) {
	fmt.Fprintf(out, "%s in %s — the plan for %s:\n\n", p.File, safeText(p.Dir), p.Site)
	for i, s := range p.Steps {
		line := fmt.Sprintf("  %d. %s", i+1, safeText(s.Title))
		if s.Detail != "" {
			line += term.Dim(" — " + safeText(s.Detail))
		}
		fmt.Fprintln(out, line)
	}
	if len(p.Commands) > 0 {
		fmt.Fprintln(out, "\n"+term.Bold("Commands from the file (they run in the project with your rights):"))
		n := 0
		for _, c := range p.Commands {
			switch c.Kind {
			case "setup":
				n++
				fmt.Fprintf(out, "  setup %d: %s\n", n, safeText(c.Command))
			case "dev":
				fmt.Fprintf(out, "  dev server (%s): %s\n", safeText(c.Name), safeText(c.Command))
			default:
				auto := ""
				if c.AutoStart {
					auto = ", starts with the stack"
				}
				fmt.Fprintf(out, "  worker %q%s: %s\n", safeText(c.Name), auto, safeText(c.Command))
			}
		}
	}
	printUpNotes(out, p)
	fmt.Fprintln(out)
}

func printUpNotes(out io.Writer, p *app.UpPlan) {
	if len(p.Notes) == 0 {
		return
	}
	fmt.Fprintln(out, "\nNotes:")
	for _, n := range p.Notes {
		fmt.Fprintln(out, "  - "+safeText(n))
	}
}

// safeText escapes the characters that could hide or rewrite part of a
// line on a terminal (controls, bidi and other invisible format
// characters); it never shortens the text. The file's parser refuses
// them already: this guards folder names and messages.
func safeText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == unicode.ReplacementChar || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) ||
			r == '\u2028' || r == '\u2029' {
			fmt.Fprintf(&b, `\u%04X`, r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Write mullion.yml for the site linked to this folder",
	Long: `Writes mullion.yml from the site's current state in Mullion: PHP branch,
Node major, server, HTTPS, domains, workers, the database and services the
.env points at, and setup commands suggested from the project (composer
install, the lockfile's install command, php artisan migrate). Review it
and commit it; a teammate runs ` + "`mullion up`" + `.

A worker that looks like it carries a secret is left out unless you
confirm. An existing file is never replaced without --force.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		a := mustApp()
		name, err := siteNameFromArgOrCwd(a, nil)
		if err != nil {
			return err
		}
		out := cmd.OutOrStdout()
		opt := app.ExportOptions{}
		if _, _, secrets, err := a.ExportProjectFileWith(name, opt); err == nil && len(secrets) > 0 && console.Interactive() {
			for i := range secrets {
				secrets[i] = safeText(secrets[i])
			}
			fmt.Fprintf(out, "These workers look like they carry a secret: %s\n", strings.Join(secrets, ", "))
			opt.KeepSecrets = askYesNo("Write them into mullion.yml anyway (it is usually committed)?", false)
		}
		path, data, notes, err := a.InitProjectFile(name, opt, initForce)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "Wrote %s:\n\n", safeText(path))
		for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
			fmt.Fprintln(out, "  "+safeText(line))
		}
		fmt.Fprintln(out)
		for _, n := range notes {
			fmt.Fprintln(out, "Note: "+safeText(n))
		}
		fmt.Fprintln(out, "Review it, commit it, and a teammate runs `mullion up` in their clone.")
		return nil
	},
}

func init() {
	upCmd.Flags().BoolVarP(&upYes, "yes", "y", false, "apply without asking (consent to run the file's commands)")
	upCmd.Flags().BoolVar(&upDryRun, "dry-run", false, "print the plan and stop")
	upCmd.Flags().BoolVar(&upSkipSetup, "skip-setup", false, "leave the setup commands out")
	upCmd.Flags().BoolVar(&upForceSetup, "setup", false, "run the setup commands even if this list ran already")
	upCmd.Flags().StringVar(&upName, "name", "", "site name for a folder that isn't linked yet")
	initCmd.Flags().BoolVar(&initForce, "force", false, "replace an existing mullion.yml")
	rootCmd.AddCommand(upCmd, initCmd)
}
