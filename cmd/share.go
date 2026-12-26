package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"pm/internal/app"
	"pm/internal/console"
	"pm/internal/qrcode"
	"pm/internal/share"
	"pm/internal/term"
)

var (
	shareFor        time.Duration
	sharePassword   string
	shareOpen       []string
	shareAcceptRisk bool
	shareNoQR       bool
	shareExtendBy   time.Duration
	shareStopAll    bool
)

const shareHelp = `Publishes one linked site through a temporary public link (a Cloudflare
quick tunnel, no account needed), behind a password, for a limited time
(1 hour by default, 24 hours at most). The site becomes reachable
from the internet through Cloudflare while the share runs; it ends by
itself at its end time, with ` + "`mullion share stop`" + `, ` + "`mullion stop`" + `, or when the
site is unlinked or renamed.

Visitors first see a small login page ("Shared from Mullion") and type
the password; a cookie keeps them in afterwards. The password is
generated (16 characters) unless you give one with --password (8 or
more; it then also lands in your shell history).

--open lets an exact path, or a "/prefix/*", through without the
password, for webhooks (Stripe can't type one). "/*" is refused. On
sites that pick the page from the query string (WordPress, Drupal, Yii)
an open path opens every public page; Mullion asks you to confirm that
with --accept-open-path-risk.

Good to know:
  - Cloudflare's quick tunnels allow 200 requests at a time and don't
    carry Server-Sent Events.
  - The app sees the visitor's address in the Cf-Connecting-Ip header.
    Any local program could send that header too, so treat it as a hint
    for logs and rate limits, not proof of identity.
  - The app's own logins and sessions still apply behind the password.
  - The site's links to https://<site>.<tld> are rewritten to the public
    address on the way out.
  - The first share downloads cloudflared (about 20-55 MB) into
    ~/.mullion/cloudflared. Your own ~/.cloudflared is never read or
    written.`

var shareCmd = &cobra.Command{
	Use:   "share [site]",
	Short: "Share a site through a temporary, password-protected public link",
	Long:  shareHelp,
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		a := mustApp()
		name, err := siteNameFromArgOrCwd(a, args)
		if err != nil {
			return err
		}
		if a.IsToolSite(name) {
			return fmt.Errorf("%s: %w", name, app.ErrToolSite)
		}
		site := a.State.FindSite(name)
		if site == nil {
			return fmt.Errorf("no site named %q", name)
		}
		for _, w := range a.ShareWarnings(name) {
			fmt.Println(term.Yellow("warning:"), w)
		}
		host := a.State.Host(*site)
		fmt.Printf("Sharing %s: it becomes reachable from the internet through Cloudflare until %s (password required).\n",
			host, time.Now().Add(shareFor).Format("15:04"))

		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		a.Progress = func(s string) { fmt.Println("  " + s) }
		v, err := a.StartShare(ctx, app.ShareInput{Site: name, Duration: shareFor, Password: sharePassword,
			Open: shareOpen, AcceptOpenPathRisk: shareAcceptRisk})
		var risk *app.OpenPathRiskError
		switch {
		case errors.As(err, &risk):
			return fmt.Errorf("%s\nPass --accept-open-path-risk to share with these open paths anyway, or leave out --open", risk.Reason)
		case errors.Is(err, context.Canceled):
			return errors.New("cancelled; nothing is shared")
		case err != nil:
			return err
		}
		printShare(v, !shareNoQR && console.Interactive())
		return nil
	},
}

// printShare shows a started share: link, password, open paths, end.
func printShare(v app.ShareView, qr bool) {
	fmt.Println()
	fmt.Printf("%s is shared until %s (%s)\n", v.Host, v.Expires.Local().Format("15:04"), leftOf(v.Expires))
	fmt.Println("  Link:      ", term.Green(v.URL))
	fmt.Println("  Password:  ", v.Password)
	if len(v.Open) > 0 {
		fmt.Println("  Open paths:", strings.Join(v.Open, ", "), "(no password)")
	}
	if v.Note != "" {
		fmt.Println("  note:", v.Note)
	}
	if qr {
		if c, err := qrcode.Encode(v.URL); err == nil {
			fmt.Println()
			fmt.Print(c.Terminal())
			fmt.Println("(the QR code holds the link only, not the password)")
		}
	}
	fmt.Printf("\nIt ends by itself at %s. `mullion share extend %s` adds an hour; `mullion share stop %s` ends it now.\n",
		v.Expires.Local().Format("15:04"), v.Site, v.Site)
}

func leftOf(t time.Time) string {
	d := time.Until(t).Round(time.Minute)
	if d < time.Minute {
		return "less than a minute left"
	}
	h, m := int(d.Hours()), int(d.Minutes())%60
	switch {
	case h == 0:
		return fmt.Sprintf("%dm left", m)
	case m == 0:
		return fmt.Sprintf("%dh left", h)
	}
	return fmt.Sprintf("%dh %dm left", h, m)
}

var shareListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the sites that are shared now",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		a := mustApp()
		list := a.Shares()
		if len(list) == 0 {
			fmt.Println("Nothing is shared.")
			return nil
		}
		for _, v := range list {
			switch v.Status {
			case share.StatusReady:
				fmt.Printf("%-20s %s  until %s (%s)\n", v.Site, v.URL, v.Expires.Local().Format("15:04"), leftOf(v.Expires))
			case share.StatusFailed:
				fmt.Printf("%-20s %s %s\n", v.Site, term.Red("failed:"), v.Error)
			default:
				fmt.Printf("%-20s starting…\n", v.Site)
			}
		}
		return nil
	},
}

var shareStopCmd = &cobra.Command{
	Use:   "stop [site]",
	Short: "End a site's share now (--all: every share)",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		a := mustApp()
		share.Sweep(a.Paths)
		if shareStopAll {
			a.StopAllShares()
			fmt.Println("Every share is stopped.")
			return nil
		}
		name, err := shareSiteName(a, args)
		if err != nil {
			return err
		}
		if _, ok := a.ShareOf(name); !ok {
			fmt.Println(name, "is not shared.")
			return nil
		}
		if err := a.StopShare(name); err != nil {
			return err
		}
		fmt.Println("Stopped sharing", name)
		return nil
	},
}

var shareExtendCmd = &cobra.Command{
	Use:   "extend [site]",
	Short: "Give a share more time (--by, 1 hour by default; 24 hours from now at most)",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		a := mustApp()
		share.Sweep(a.Paths)
		name, err := shareSiteName(a, args)
		if err != nil {
			return err
		}
		v, err := a.ExtendShare(name, shareExtendBy)
		if err != nil {
			return err
		}
		fmt.Printf("%s is shared until %s (%s)\n", name, v.Expires.Local().Format("15:04"), leftOf(v.Expires))
		return nil
	},
}

// shareSiteName is the named site, or the current directory's, or the
// only shared one.
func shareSiteName(a *app.App, args []string) (string, error) {
	if len(args) == 0 {
		if list := a.Shares(); len(list) == 1 {
			if n, err := siteNameFromArgOrCwd(a, nil); err != nil || n == list[0].Site {
				return list[0].Site, nil
			}
		}
	}
	return siteNameFromArgOrCwd(a, args)
}

// shareServeCmd is the hidden process behind one share: started detached
// by `mullion share` or the panel, with its options as JSON on standard
// input (the password never appears in a command line or environment).
var shareServeCmd = &cobra.Command{
	Use:    "share-serve",
	Hidden: true,
	Args:   cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return mustApp().ServeShare(context.Background(), os.Stdin)
	},
}

func init() {
	shareCmd.Flags().DurationVar(&shareFor, "for", time.Hour, "how long the link works (30m, 1h, 4h, 8h… at most 24h)")
	shareCmd.Flags().StringVar(&sharePassword, "password", "", "the visitors' password (8+ characters; generated when left out)")
	shareCmd.Flags().StringArrayVar(&shareOpen, "open", nil, "a path (or /prefix/*) that skips the password, for webhooks; repeatable")
	shareCmd.Flags().BoolVar(&shareAcceptRisk, "accept-open-path-risk", false, "share with open paths on a site that routes by query string (WordPress, Drupal, Yii)")
	shareCmd.Flags().BoolVar(&shareNoQR, "no-qr", false, "don't draw the QR code of the link")
	shareExtendCmd.Flags().DurationVar(&shareExtendBy, "by", time.Hour, "how much longer")
	shareStopCmd.Flags().BoolVar(&shareStopAll, "all", false, "stop every share")
	shareCmd.AddCommand(shareListCmd, shareStopCmd, shareExtendCmd)
	rootCmd.AddCommand(shareCmd, shareServeCmd)
}
