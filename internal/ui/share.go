package ui

// The panel's side of sharing a site (app/share.go does the work):
// share.js draws the project page's Share dialog and live card, the
// badge on site cards and tabs, and the Overview line, over
// /api/share/{info,start,stop,extend,list}. The password is only ever
// sent by info, for the project page that asks for it — never by list,
// which every page polls, or by a job result.

import (
	"context"
	_ "embed"
	"errors"
	"net/http"
	"time"

	"pm/internal/app"
	"pm/internal/detect"
	"pm/internal/qrcode"
	"pm/internal/share"
)

//go:embed share.js
var shareJS []byte

//go:embed share.css
var shareCSS []byte

// shareOps are the app's share operations, variables so tests (and the
// manual panel check) can stand in for them.
var shareOps = struct {
	list     func(a *app.App) []app.ShareView
	of       func(a *app.App, site string) (app.ShareView, bool)
	start    func(ctx context.Context, a *app.App, in app.ShareInput) (app.ShareView, error)
	stop     func(a *app.App, site string) error
	extend   func(a *app.App, site string, by time.Duration) (app.ShareView, error)
	warnings func(a *app.App, site string) []string
}{
	list: func(a *app.App) []app.ShareView { return a.Shares() },
	of:   func(a *app.App, site string) (app.ShareView, bool) { return a.ShareOf(site) },
	start: func(ctx context.Context, a *app.App, in app.ShareInput) (app.ShareView, error) {
		return a.StartShare(ctx, in)
	},
	stop:     func(a *app.App, site string) error { return a.StopShare(site) },
	extend:   func(a *app.App, site string, by time.Duration) (app.ShareView, error) { return a.ExtendShare(site, by) },
	warnings: func(a *app.App, site string) []string { return a.ShareWarnings(site) },
}

// shareStarts remembers each site's running start job, so a page opened
// meanwhile follows it.
var shareStarts = &installRegistry{m: map[string]string{}}

// shareInfo is what the project page's Share button and live card need.
type shareInfo struct {
	Site      string `json:"site"`
	Host      string `json:"host"`
	Framework string `json:"framework,omitempty"`
	// Refused is why this site can't be shared at all (a tool site).
	Refused  string   `json:"refused,omitempty"`
	Warnings []string `json:"warnings"`
	// OpenPathRisk explains why open paths need confirming here.
	OpenPathRisk string `json:"openPathRisk,omitempty"`
	// Exposed names files in the web root usually kept private; sharing
	// needs a confirmation that lists them.
	Exposed []string `json:"exposed,omitempty"`
	// Password is a fresh suggestion for the dialog.
	Password   string         `json:"password,omitempty"`
	MaxMinutes int            `json:"maxMinutes"`
	Job        string         `json:"job,omitempty"` // a running start
	Share      *app.ShareView `json:"share,omitempty"`
	QR         string         `json:"qr,omitempty"` // SVG of the link
}

func registerShare(api apiRegistrar, mux *http.ServeMux) {
	serve := func(path, contentType string, data []byte) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("Cache-Control", "no-cache")
			w.Write(data)
		})
	}
	serve("/share.js", "text/javascript; charset=utf-8", shareJS)
	serve("/share.css", "text/css; charset=utf-8", shareCSS)

	type siteReq struct {
		Site string `json:"site"`
	}
	api("/api/share/info", func(a *app.App, r *http.Request) (any, error) {
		var in siteReq
		if err := decodeBody(r, &in); err != nil {
			return nil, err
		}
		s, err := projectSite(a, in.Site)
		if err != nil {
			return nil, err
		}
		out := shareInfo{Site: s.Name, Host: a.State.Host(*s), Warnings: []string{},
			MaxMinutes: int(share.MaxDuration.Minutes()), Job: shareStarts.running(s.Name)}
		if a.IsToolSite(s.Name) {
			out.Refused = app.ErrToolSite.Error() + "."
			return out, nil
		}
		out.Framework = detect.Project(s.Path).Framework
		out.OpenPathRisk = share.OpenPathRisk(out.Framework)
		if w := shareOps.warnings(a, s.Name); w != nil {
			out.Warnings = w
		}
		out.Exposed = a.ExposedFiles(s.Name)
		out.Password = app.GenerateSharePassword()
		if v, ok := shareOps.of(a, s.Name); ok {
			out.Share = &v
			if v.URL != "" && v.Status == share.StatusReady {
				if c, err := qrcode.Encode(v.URL); err == nil {
					out.QR = c.SVG()
				}
			}
		}
		return out, nil
	})
	api("/api/share/list", func(a *app.App, r *http.Request) (any, error) {
		list := shareOps.list(a)
		for i := range list {
			list[i].Password = ""
		}
		return list, nil
	})
	api("/api/share/start", func(a *app.App, r *http.Request) (any, error) {
		var in struct {
			Site       string   `json:"site"`
			Minutes    int      `json:"minutes"`
			Password   string   `json:"password"`
			Open       []string `json:"open"`
			AcceptRisk bool     `json:"acceptRisk"`
			AcceptExp  bool     `json:"acceptExposed"`
		}
		if err := decodeBody(r, &in); err != nil {
			return nil, err
		}
		s, err := projectSite(a, in.Site)
		if err != nil {
			return nil, err
		}
		// Answered at once, before any job starts.
		if a.IsToolSite(s.Name) {
			return nil, app.ErrToolSite
		}
		if in.Password != "" {
			if err := app.CheckSharePassword(in.Password); err != nil {
				return nil, err
			}
		}
		if in.Minutes <= 0 || time.Duration(in.Minutes)*time.Minute > share.MaxDuration {
			return nil, errors.New("pick how long the link should work")
		}
		if id := shareStarts.running(s.Name); id != "" {
			return map[string]string{"job": id}, nil
		}
		site := s.Name
		id := startCancellable(func(ctx context.Context, setStatus func(string), _ func([]byte)) (any, error) {
			a.Progress = setStatus
			v, err := shareOps.start(ctx, a, app.ShareInput{Site: site, Duration: time.Duration(in.Minutes) * time.Minute,
				Password: in.Password, Open: in.Open, AcceptOpenPathRisk: in.AcceptRisk, AcceptExposedFiles: in.AcceptExp})
			if err != nil {
				return nil, err
			}
			v.Password = "" // the page reads it from info
			return v, nil
		})
		shareStarts.remember(site, id)
		return map[string]string{"job": id}, nil
	})
	api("/api/share/stop", func(a *app.App, r *http.Request) (any, error) {
		var in siteReq
		if err := decodeBody(r, &in); err != nil {
			return nil, err
		}
		return nil, shareOps.stop(a, in.Site)
	})
	api("/api/share/extend", func(a *app.App, r *http.Request) (any, error) {
		var in struct {
			Site    string `json:"site"`
			Minutes int    `json:"minutes"`
		}
		if err := decodeBody(r, &in); err != nil {
			return nil, err
		}
		v, err := shareOps.extend(a, in.Site, time.Duration(in.Minutes)*time.Minute)
		v.Password = ""
		return v, err
	})
}
