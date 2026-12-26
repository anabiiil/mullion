package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"pm/internal/app"
)

var (
	serverWorker bool
	serverPHP    string
	serverSetDef bool
)

var serverCmd = &cobra.Command{
	Use:   "server <site> [fpm|frankenphp]\n  mullion server --default [fpm|frankenphp]",
	Short: "Choose what runs a PHP site: the shared php-fpm or its own FrankenPHP server",
	Long: `Runs a PHP site on the shared php-fpm (the default) or on its own
FrankenPHP server behind Mullion's Caddy. FrankenPHP embeds its own PHP:
the site gets the FrankenPHP build of its PHP version (--php 8.4 picks
another), downloaded the first time it is needed. --worker runs Laravel
Octane's FrankenPHP worker mode (needs laravel/octane in the project).

With only a site, prints which server runs it.

--default chooses the server newly linked PHP sites get (sites linked
already keep theirs); with no value it prints the current default. If
FrankenPHP can't be set up for a new site (no build for its PHP version,
offline), the site stays on php-fpm and linking says why.`,
	Args: cobra.RangeArgs(0, 2),
	RunE: func(cmd *cobra.Command, args []string) error {
		a := mustApp()
		if serverSetDef {
			return defaultServerCmd(a, args)
		}
		if len(args) == 0 {
			return cmd.Help()
		}
		name := slugify(args[0])
		site := a.State.FindSite(name)
		if site == nil {
			return fmt.Errorf("no site named %q", name)
		}
		if len(args) == 1 {
			if serverWorker || serverPHP != "" {
				return fmt.Errorf("--worker and --php need a server: mullion server %s frankenphp --php 8.4", name)
			}
			return serverStatus(a, name)
		}
		progress := func(s string) { fmt.Println(s) }
		if err := a.SetSiteServer(cmd.Context(), name, args[1], serverPHP, serverWorker, progress); err != nil {
			return err
		}
		site = a.State.FindSite(name)
		if site.OnFranken() {
			mode := ""
			if site.Franken.Worker {
				mode = " in worker mode"
			}
			fmt.Printf("%s now runs on FrankenPHP %s%s\n", a.State.Host(*site), site.Franken.Tag, mode)
		} else {
			fmt.Printf("%s now runs on php-fpm\n", a.State.Host(*site))
		}
		return nil
	},
}

// defaultServerCmd prints (no value) or sets the server new PHP sites get.
func defaultServerCmd(a *app.App, args []string) error {
	if len(args) > 1 || serverWorker || serverPHP != "" {
		return fmt.Errorf("usage: mullion server --default [fpm|frankenphp]")
	}
	if len(args) == 1 {
		if err := a.SetDefaultServer(args[0]); err != nil {
			return err
		}
	}
	if a.State.Config.DefaultServer == "frankenphp" {
		fmt.Println("New PHP sites run on FrankenPHP (sites linked already keep theirs).")
	} else {
		fmt.Println("New PHP sites run on php-fpm.")
	}
	return nil
}

func serverStatus(a *app.App, name string) error {
	info, err := a.FrankenInfo(name)
	if err != nil {
		return err
	}
	if info.Server != "frankenphp" {
		fmt.Println("server:   php-fpm")
		if len(info.Installed) > 0 {
			fmt.Println("frankenphp installed: " + strings.Join(info.Installed, ", "))
		}
		return nil
	}
	mode := "classic"
	if info.Worker {
		mode = "worker (Laravel Octane)"
	}
	state := "stopped"
	if info.Running {
		state = "running"
	}
	fmt.Printf("server:   FrankenPHP %s\n", info.Tag)
	if info.PHPVersion != "" {
		fmt.Printf("php:      %s\n", info.PHPVersion)
	}
	fmt.Printf("mode:     %s\n", mode)
	if info.Worker {
		reload := "off"
		if info.Octane.Watch && info.Octane.WatchNote == "" {
			reload = "on"
		}
		fmt.Printf("workers:  %d (auto reload %s — more: mullion octane %s)\n", info.Octane.Workers, reload, name)
	}
	fmt.Printf("state:    %s on 127.0.0.1:%d\n", state, info.Port)
	fmt.Printf("log:      %s\n", info.Log)
	return nil
}

var frankenCmd = &cobra.Command{
	Use:   "frankenphp",
	Short: "Manage the FrankenPHP builds sites run on (one per PHP version)",
}

var frankenListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the installed FrankenPHP builds and the ones you can install",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		a := mustApp()
		b := a.FrankenBuilds(cmd.Context())
		if len(b.Installed) == 0 {
			fmt.Println("installed: none")
		} else {
			fmt.Println("installed:")
			for _, ib := range b.Installed {
				php := ib.PHP
				if php == "" {
					php = "PHP unknown"
				} else {
					php = "PHP " + php
				}
				line := fmt.Sprintf("  %-22s %s", ib.ID, php)
				if len(ib.Sites) > 0 {
					line += "  sites: " + strings.Join(ib.Sites, ", ")
				}
				if ib.Update != "" {
					line += "  update: " + ib.Update
				}
				fmt.Println(line)
			}
		}
		switch {
		case !b.Supported:
			fmt.Println("available: " + b.Error)
		case b.Error != "":
			fmt.Println("available: could not check — " + b.Error)
		case len(b.Available) == 0:
			fmt.Println("available: none")
		default:
			fmt.Println("available:")
			for _, r := range b.Available {
				fmt.Printf("  PHP %-6s %s (mullion frankenphp install %s)\n", r.Branch, r.ID, r.Branch)
			}
		}
		return nil
	},
}

var frankenInstallCmd = &cobra.Command{
	Use:   "install <php-version>",
	Short: "Install the FrankenPHP build of a PHP version (8.4)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		a := mustApp()
		id, err := a.InstallFrankenBranch(cmd.Context(), args[0], func(s string) { fmt.Println(s) })
		if err != nil {
			return err
		}
		fmt.Printf("FrankenPHP %s is installed\n", id)
		return nil
	},
}

var frankenUpdateCmd = &cobra.Command{
	Use:   "update [<php-version>]",
	Short: "Install newer FrankenPHP builds and move their PHP version's sites onto them",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		a := mustApp()
		branch := ""
		if len(args) == 1 {
			branch = args[0]
		}
		ids, err := a.UpdateFranken(cmd.Context(), branch, func(s string) { fmt.Println(s) })
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			fmt.Println("FrankenPHP is up to date")
			return nil
		}
		for _, id := range ids {
			fmt.Printf("Updated to FrankenPHP %s\n", id)
		}
		return nil
	},
}

var frankenUninstallCmd = &cobra.Command{
	Use:   "uninstall <id>",
	Short: "Delete an installed FrankenPHP build no site runs on",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		a := mustApp()
		if err := a.UninstallFranken(args[0]); err != nil {
			return err
		}
		fmt.Printf("FrankenPHP %s uninstalled\n", args[0])
		return nil
	},
}

func init() {
	serverCmd.Flags().BoolVar(&serverWorker, "worker", false, "run Laravel Octane's FrankenPHP worker mode")
	serverCmd.Flags().BoolVar(&serverSetDef, "default", false, "show or set the server newly linked PHP sites get")
	serverCmd.Flags().StringVar(&serverPHP, "php", "", "FrankenPHP's PHP version (8.4); defaults to the site's")
	frankenCmd.AddCommand(frankenListCmd, frankenInstallCmd, frankenUpdateCmd, frankenUninstallCmd)
	rootCmd.AddCommand(serverCmd, frankenCmd)
}
