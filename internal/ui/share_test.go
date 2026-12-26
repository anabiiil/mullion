package ui

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"pm/internal/app"
	"pm/internal/config"
	"pm/internal/share"
)

// shareSandboxPanel is a panel over a sandbox HOME with a site "shop"
// (a WordPress folder, so open paths need confirming) and a tool site,
// and the app's share operations replaced by a recorder.
func shareSandboxPanel(t *testing.T) (*httptest.Server, *fakeShareOps) {
	t.Helper()
	home := t.TempDir()
	if runtime.GOOS == "windows" {
		t.Setenv("SystemDrive", home)
	} else {
		t.Setenv("HOME", home)
	}
	a, err := app.New()
	if err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(t.TempDir(), "shop")
	os.MkdirAll(filepath.Join(proj, "wp-content"), 0o755)
	os.WriteFile(filepath.Join(proj, ".env"), []byte("APP_DEBUG=true\n"), 0o600)
	a.State.AddSite(config.Site{Name: "shop", Path: proj, Kind: "php"})
	a.State.AddSite(config.Site{Name: "phpmyadmin", Path: filepath.Join(a.Paths.Home, "phpmyadmin"), Kind: "php"})
	if err := a.State.Save(); err != nil {
		t.Fatal(err)
	}
	f := &fakeShareOps{}
	old := shareOps
	shareOps.list = func(*app.App) []app.ShareView {
		if f.live == nil {
			return []app.ShareView{}
		}
		return []app.ShareView{*f.live}
	}
	shareOps.of = func(_ *app.App, site string) (app.ShareView, bool) {
		if f.live == nil || f.live.Site != site {
			return app.ShareView{}, false
		}
		return *f.live, true
	}
	shareOps.start = func(_ context.Context, _ *app.App, in app.ShareInput) (app.ShareView, error) {
		f.mu.Lock()
		f.started = append(f.started, in)
		f.mu.Unlock()
		v := app.ShareView{Site: in.Site, URL: "https://x-y.trycloudflare.com", Password: "pw-from-start", Status: share.StatusReady,
			Expires: time.Now().Add(in.Duration)}
		return v, nil
	}
	shareOps.stop = func(_ *app.App, site string) error { f.stopped = append(f.stopped, site); return nil }
	shareOps.extend = func(_ *app.App, site string, by time.Duration) (app.ShareView, error) {
		f.extended = append(f.extended, by)
		return app.ShareView{Site: site, Password: "should-not-leak", Expires: time.Now().Add(by)}, nil
	}
	t.Cleanup(func() { shareOps = old })
	srv := httptest.NewServer(newMux("tok"))
	t.Cleanup(srv.Close)
	return srv, f
}

type fakeShareOps struct {
	mu       sync.Mutex // started is written by the start job's goroutine
	live     *app.ShareView
	started  []app.ShareInput
	stopped  []string
	extended []time.Duration
}

// startedNow copies the recorded starts under the lock.
func (f *fakeShareOps) startedNow() []app.ShareInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]app.ShareInput(nil), f.started...)
}

func TestShareInfo(t *testing.T) {
	srv, f := shareSandboxPanel(t)
	var info shareInfo
	if ok, msg := postJSON(t, srv, "/api/share/info", map[string]string{"site": "phpmyadmin"}, &info); !ok {
		t.Fatal(msg)
	}
	if info.Refused == "" || info.Password != "" {
		t.Fatalf("tool site info = %+v", info)
	}
	info = shareInfo{}
	if ok, msg := postJSON(t, srv, "/api/share/info", map[string]string{"site": "shop"}, &info); !ok {
		t.Fatal(msg)
	}
	if info.Refused != "" || len(info.Password) < 16 || info.Host != "shop.test" || info.Share != nil || info.QR != "" {
		t.Fatalf("info = %+v", info)
	}
	if !strings.Contains(info.OpenPathRisk, "WordPress") || len(info.Warnings) != 1 || !strings.Contains(info.Warnings[0], "APP_DEBUG") {
		t.Fatalf("risk %q warnings %q", info.OpenPathRisk, info.Warnings)
	}
	if info.MaxMinutes != 24*60 {
		t.Fatalf("max %d", info.MaxMinutes)
	}

	// A live share: info carries its password and the link's QR code;
	// the list every page polls carries neither.
	f.live = &app.ShareView{Site: "shop", URL: "https://x-y.trycloudflare.com", Password: "the-secret-pw", Status: share.StatusReady, Expires: time.Now().Add(time.Hour)}
	info = shareInfo{}
	postJSON(t, srv, "/api/share/info", map[string]string{"site": "shop"}, &info)
	if info.Share == nil || info.Share.Password != "the-secret-pw" || !strings.HasPrefix(info.QR, "<svg") {
		t.Fatalf("live info = %+v", info)
	}
	var list []app.ShareView
	if ok, msg := postJSON(t, srv, "/api/share/list", map[string]string{}, &list); !ok {
		t.Fatal(msg)
	}
	if len(list) != 1 || list[0].Password != "" || list[0].URL == "" {
		t.Fatalf("list = %+v", list)
	}
}

func TestShareStartStopExtend(t *testing.T) {
	srv, f := shareSandboxPanel(t)
	// Refused at once, before a job: tool sites, a short password, no
	// duration.
	for _, body := range []map[string]any{
		{"site": "phpmyadmin", "minutes": 60},
		{"site": "shop", "minutes": 60, "password": "short"},
		{"site": "shop", "minutes": 0},
		{"site": "shop", "minutes": 25 * 60},
	} {
		if ok, _ := postJSON(t, srv, "/api/share/start", body, nil); ok {
			t.Fatalf("%v accepted", body)
		}
	}
	if len(f.startedNow()) != 0 {
		t.Fatal("a refused share was started")
	}
	var job struct{ Job string }
	if ok, msg := postJSON(t, srv, "/api/share/start", map[string]any{"site": "shop", "minutes": 30, "password": "",
		"open": []string{"/hook"}, "acceptRisk": true}, &job); !ok {
		t.Fatal(msg)
	}
	var st JobStatus
	for i := 0; i < 100; i++ {
		postJSON(t, srv, "/api/job", map[string]string{"id": job.Job}, &st)
		if st.Done {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !st.Done || st.Error != "" {
		t.Fatalf("job = %+v", st)
	}
	if res, _ := st.Result.(map[string]any); res["password"] != nil || res["url"] == nil {
		t.Fatalf("job result = %v (the password must come from info only)", st.Result)
	}
	if st := f.startedNow(); len(st) != 1 || st[0].Duration != 30*time.Minute || !st[0].AcceptOpenPathRisk || st[0].Open[0] != "/hook" {
		t.Fatalf("started = %+v", st)
	}
	var v app.ShareView
	if ok, msg := postJSON(t, srv, "/api/share/extend", map[string]any{"site": "shop", "minutes": 60}, &v); !ok {
		t.Fatal(msg)
	}
	if v.Password != "" || len(f.extended) != 1 || f.extended[0] != time.Hour {
		t.Fatalf("extend: %+v %v", v, f.extended)
	}
	if ok, msg := postJSON(t, srv, "/api/share/stop", map[string]string{"site": "shop"}, nil); !ok || len(f.stopped) != 1 {
		t.Fatalf("stop: %v %s", f.stopped, msg)
	}
}

func TestShareAssetsServed(t *testing.T) {
	srv, _ := shareSandboxPanel(t)
	for _, p := range []string{"/share.js", "/share.css"} {
		res, err := srv.Client().Get(srv.URL + p)
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("%s: %v %v", p, err, res)
		}
		res.Body.Close()
	}
}

// I1: info names what the web root would hand out, and start passes the
// confirmation on.
func TestShareInfoNamesExposedFiles(t *testing.T) {
	srv, f := shareSandboxPanel(t)
	a, _ := app.New()
	dir := a.State.FindSite("shop").Path
	os.WriteFile(filepath.Join(dir, "db.sqlite"), []byte("x"), 0o600)
	var info shareInfo
	postJSON(t, srv, "/api/share/info", map[string]string{"site": "shop"}, &info)
	got := strings.Join(info.Exposed, " ")
	if !strings.Contains(got, ".env") || !strings.Contains(got, "db.sqlite") {
		t.Fatalf("exposed = %q", got)
	}
	var job struct{ Job string }
	postJSON(t, srv, "/api/share/start", map[string]any{"site": "shop", "minutes": 30, "acceptExposed": true}, &job)
	for i := 0; i < 100 && len(f.startedNow()) == 0; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if st := f.startedNow(); len(st) != 1 || !st[0].AcceptExposedFiles {
		t.Fatalf("started = %+v", st)
	}
}

// B4: unlinking a shared site tells the page the public link was ended.
func TestUnlinkReportsTheEndedShare(t *testing.T) {
	srv, _ := shareSandboxPanel(t)
	a, _ := app.New()
	os.MkdirAll(a.Paths.SharesDir(), 0o700)
	data, _ := json.Marshal(share.State{Site: "shop", PID: 999_999_0, Status: share.StatusReady, Expires: time.Now().Add(time.Hour)})
	os.WriteFile(filepath.Join(a.Paths.SharesDir(), "shop.json"), data, 0o600)
	var out struct{ ShareEnded string }
	if ok, msg := postJSON(t, srv, "/api/sites/unlink", map[string]string{"Name": "shop"}, &out); !ok {
		t.Fatal(msg)
	}
	if !strings.Contains(out.ShareEnded, "public link was ended") {
		t.Fatalf("answer %+v", out)
	}
}
