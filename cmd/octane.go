package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"pm/internal/app"
	"pm/internal/config"
)

var (
	octaneWorkers int
	octaneWatch   bool
)

var octaneCmd = &cobra.Command{
	Use:   "octane [status|install|on|off|reload] [site]",
	Short: "Laravel Octane on FrankenPHP: worker mode, worker count, auto reload, reload now",
	Long: `Laravel Octane runs a site's app in memory on its own FrankenPHP server
(worker mode), so requests skip booting Laravel. Without a site, the one
linked to the current folder is used.

  status   (default) Octane's state for the site
  install  composer require laravel/octane in the project, with the PHP
           the site uses, then turn worker mode on
  on       worker mode on (switches the site to FrankenPHP if needed):
             --workers N     how many workers, 1-64 (default 2)
             --watch=false   no auto reload; the default restarts the
                             workers when you edit code
  off      worker mode off; the worker count and auto reload setting are kept
  reload   restart the workers now, without dropping the site

Worker mode keeps the app in memory between requests: static properties
and singletons that hold a request or user leak from one request to the
next. Auto reload needs Octane 2.11.0 or newer and is off while
production-like mode is on.

  mullion octane on --workers 4
  mullion octane reload blog`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error { return octaneStatus(args) },
}

var octaneStatusCmd = &cobra.Command{
	Use:   "status [site]",
	Short: "Show a site's Octane state",
	Args:  cobra.MaximumNArgs(1),
	RunE:  func(cmd *cobra.Command, args []string) error { return octaneStatus(args) },
}

var octaneInstallCmd = &cobra.Command{
	Use:   "install [site]",
	Short: "Add laravel/octane to the project and turn worker mode on",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		a := mustApp()
		site, err := octaneSite(a, args)
		if err != nil {
			return err
		}
		info, err := a.FrankenInfo(site.Name)
		if err != nil {
			return err
		}
		if _, _, err := octanePlan(info.Octane, octaneWorkers, cmd.Flags().Changed("workers"),
			octaneWatch, cmd.Flags().Changed("watch")); err != nil {
			return err // before Composer runs for minutes
		}
		if !info.Octane.Installed {
			fmt.Printf("Running: composer require laravel/octane (in %s)\n", site.Path)
			if err := a.InstallOctane(cmd.Context(), site.Name, func(b []byte) { os.Stdout.Write(b) }); err != nil {
				return err
			}
			// InstallOctane read the state from disk again when Composer was done.
			if info, err = a.FrankenInfo(site.Name); err != nil {
				return err
			}
		} else {
			fmt.Printf("Laravel Octane %s is already installed in %s\n", info.Octane.Version, site.Name)
		}
		return octaneTurnOn(cmd, a, site.Name, info.Octane, octaneWorkers, cmd.Flags().Changed("workers"),
			octaneWatch, cmd.Flags().Changed("watch"))
	},
}

var octaneOnCmd = &cobra.Command{
	Use:   "on [site]",
	Short: "Turn worker mode on (--workers N, --watch=false)",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		a := mustApp()
		site, err := octaneSite(a, args)
		if err != nil {
			return err
		}
		info, err := a.FrankenInfo(site.Name)
		if err != nil {
			return err
		}
		if !info.Octane.Installed {
			hint := ""
			if info.Octane.CanInstall {
				hint = " — run: mullion octane install " + site.Name
			} else if info.Octane.InstallNote != "" {
				hint = " — " + info.Octane.InstallNote
			}
			return fmt.Errorf("Laravel Octane is not installed in %s%s", site.Name, hint)
		}
		return octaneTurnOn(cmd, a, site.Name, info.Octane, octaneWorkers, cmd.Flags().Changed("workers"),
			octaneWatch, cmd.Flags().Changed("watch"))
	},
}

var octaneOffCmd = &cobra.Command{
	Use:   "off [site]",
	Short: "Turn worker mode off (the settings are kept)",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		a := mustApp()
		site, err := octaneSite(a, args)
		if err != nil {
			return err
		}
		if !site.OnFranken() || site.Franken == nil || !site.Franken.Worker {
			fmt.Printf("%s is not in worker mode\n", site.Name)
			return nil
		}
		if err := a.SetSiteServer(cmd.Context(), site.Name, "frankenphp", "", false, func(s string) { fmt.Println(s) }); err != nil {
			return err
		}
		fmt.Printf("%s is out of worker mode (still on FrankenPHP; its worker count and auto reload setting are kept)\n", a.State.Host(*site))
		return nil
	},
}

var octaneReloadCmd = &cobra.Command{
	Use:   "reload [site]",
	Short: "Restart the workers now, without dropping the site",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		a := mustApp()
		site, err := octaneSite(a, args)
		if err != nil {
			return err
		}
		if err := a.ReloadOctane(site.Name); err != nil {
			return err
		}
		fmt.Printf("Reloaded %s's workers\n", site.Name)
		return nil
	},
}

// octaneSite is the site named by the argument, or else the one linked
// to the current folder.
func octaneSite(a *app.App, args []string) (*config.Site, error) {
	if len(args) == 1 {
		site := a.State.FindSite(slugify(args[0]))
		if site == nil {
			return nil, fmt.Errorf("no site named %q", args[0])
		}
		if !site.IsPHP() {
			return nil, fmt.Errorf("%s is not a PHP site", site.Name)
		}
		return site, nil
	}
	dir, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	site := a.State.FindSiteByPath(dir)
	if site == nil {
		return nil, fmt.Errorf("the current folder is not a linked site — name one: mullion octane <command> <site>")
	}
	if !site.IsPHP() {
		return nil, fmt.Errorf("%s is not a PHP site", site.Name)
	}
	return site, nil
}

// octanePlan is octaneSettings checked: the worker count has to be valid
// before anything slow (Composer) starts.
func octanePlan(cur app.OctaneInfo, workers int, workersGiven bool, watch, watchGiven bool) (int, bool, error) {
	w, wa := octaneSettings(cur, workers, workersGiven, watch, watchGiven)
	return w, wa, app.ValidateOctaneWorkers(w)
}

// octaneSettings is the worker count and auto reload setting to apply:
// what was given, else what the site has now.
func octaneSettings(cur app.OctaneInfo, workers int, workersGiven bool, watch, watchGiven bool) (int, bool) {
	w, wa := cur.Workers, cur.Watch
	if workersGiven {
		w = workers
	}
	if watchGiven {
		wa = watch
	}
	return w, wa
}

func octaneTurnOn(cmd *cobra.Command, a *app.App, name string, cur app.OctaneInfo, workers int, workersGiven bool, watch, watchGiven bool) error {
	w, wa, err := octanePlan(cur, workers, workersGiven, watch, watchGiven)
	if err != nil {
		return err
	}
	if err := a.EnableOctane(cmd.Context(), name, w, wa, func(s string) { fmt.Println(s) }); err != nil {
		return err
	}
	info, err := a.FrankenInfo(name)
	if err != nil {
		return err
	}
	fmt.Printf("%s now runs in Octane worker mode\n", name)
	for _, l := range octaneStatusLines(name, info) {
		fmt.Println(l)
	}
	return nil
}

func octaneStatus(args []string) error {
	a := mustApp()
	site, err := octaneSite(a, args)
	if err != nil {
		return err
	}
	info, err := a.FrankenInfo(site.Name)
	if err != nil {
		return err
	}
	for _, l := range octaneStatusLines(site.Name, info) {
		fmt.Println(l)
	}
	return nil
}

// octaneStatusLines is what `mullion octane status` prints.
func octaneStatusLines(site string, info app.FrankenInfo) []string {
	o := info.Octane
	var out []string
	add := func(label, value string) { out = append(out, fmt.Sprintf("%-13s%s", label+":", value)) }
	add("site", site)
	switch {
	case info.Server != "frankenphp":
		add("server", "php-fpm")
	case info.Worker:
		state := "stopped"
		if info.Running {
			state = "running"
		}
		add("server", fmt.Sprintf("FrankenPHP %s in worker mode (%s on 127.0.0.1:%d)", info.Tag, state, info.Port))
	default:
		add("server", fmt.Sprintf("FrankenPHP %s, classic mode (not worker mode)", info.Tag))
	}
	if !o.Installed {
		line := "not installed"
		switch {
		case o.CanInstall:
			line += " — run: mullion octane install " + site
		case o.InstallNote != "":
			line += " — " + o.InstallNote
		}
		add("octane", line)
	} else {
		line := "laravel/octane " + o.Version
		if o.Laravel != "" {
			line += " (Laravel " + o.Laravel + ")"
		}
		add("octane", line)
	}
	add("workers", fmt.Sprintf("%d", o.Workers))
	reload := "off"
	switch {
	case !o.Watch:
	case o.WatchNote != "":
		reload = "off — " + o.WatchNote
	case o.Installed:
		reload = "on (the workers restart when you edit code)"
	default:
		reload = "on (once Octane is installed)"
	}
	add("auto reload", reload)
	if o.Installed && info.Worker {
		out = append(out, "",
			"Worker mode keeps the app in memory: static properties and singletons holding a request or user leak between requests.",
			"After changes Octane doesn't watch: mullion octane reload "+site)
	}
	return out
}

func init() {
	for _, c := range []*cobra.Command{octaneOnCmd, octaneInstallCmd} {
		c.Flags().IntVar(&octaneWorkers, "workers", 0, "how many workers, 1-64 (default 2, or what the site already has)")
		c.Flags().BoolVar(&octaneWatch, "watch", true, "auto reload: restart the workers when code changes (--watch=false to turn it off)")
	}
	octaneCmd.AddCommand(octaneStatusCmd, octaneInstallCmd, octaneOnCmd, octaneOffCmd, octaneReloadCmd)
	rootCmd.AddCommand(octaneCmd)
}
