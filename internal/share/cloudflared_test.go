package share

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func digest(b []byte) string {
	h := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(h[:])
}

func tgz(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg})
	tw.Write(content)
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// fakeGitHub serves a releases/latest answer and its assets.
func fakeGitHub(t *testing.T, assets map[string][]byte, digests map[string]string) (*httptest.Server, *int32) {
	t.Helper()
	var downloads int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest" {
			type asset struct {
				Name   string `json:"name"`
				URL    string `json:"browser_download_url"`
				Size   int    `json:"size"`
				Digest string `json:"digest"`
			}
			var list []asset
			for name, b := range assets {
				d, ok := digests[name]
				if !ok {
					d = digest(b)
				}
				list = append(list, asset{name, srv.URL + "/dl/" + name, len(b), d})
			}
			json.NewEncoder(w).Encode(map[string]any{"tag_name": "2026.12.2", "assets": list})
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/dl/")
		atomic.AddInt32(&downloads, 1)
		w.Write(assets[name])
	}))
	t.Cleanup(srv.Close)
	old := releasesAPI
	releasesAPI = srv.URL + "/latest"
	t.Cleanup(func() { releasesAPI = old })
	return srv, &downloads
}

func TestCloudflaredAssetNames(t *testing.T) {
	cases := map[[2]string]string{
		{"darwin", "arm64"}:  "cloudflared-darwin-arm64.tgz",
		{"darwin", "amd64"}:  "cloudflared-darwin-amd64.tgz",
		{"windows", "amd64"}: "cloudflared-windows-amd64.exe",
	}
	for k, want := range cases {
		if got, err := cloudflaredAsset(k[0], k[1]); err != nil || got != want {
			t.Errorf("%v: %q %v", k, got, err)
		}
	}
	for _, k := range [][2]string{{"linux", "amd64"}, {"windows", "arm64"}, {"darwin", "386"}} {
		if _, err := cloudflaredAsset(k[0], k[1]); err == nil {
			t.Errorf("%v: no error", k)
		}
	}
}

func TestEnsureCloudflaredVerifiesAndInstalls(t *testing.T) {
	bin := []byte("#!/bin/sh\necho fake cloudflared\n")
	_, downloads := fakeGitHub(t, map[string][]byte{
		"cloudflared-darwin-arm64.tgz":  tgz(t, "cloudflared", bin),
		"cloudflared-windows-amd64.exe": bin,
	}, nil)
	for _, goos := range []string{"darwin", "windows"} {
		paths := testPaths(t)
		var msgs []string
		exe, err := ensureCloudflared(context.Background(), paths, goos, map[string]string{"darwin": "arm64", "windows": "amd64"}[goos], func(m string) { msgs = append(msgs, m) })
		if err != nil {
			t.Fatalf("%s: %v", goos, err)
		}
		want := filepath.Join(paths.CloudflaredDir(), map[string]string{"darwin": "cloudflared", "windows": "cloudflared.exe"}[goos])
		if exe != want {
			t.Fatalf("%s: exe %q, want %q", goos, exe, want)
		}
		if got, _ := os.ReadFile(exe); !bytes.Equal(got, bin) {
			t.Fatalf("%s: installed %q", goos, got)
		}
		if len(msgs) == 0 {
			t.Errorf("%s: no progress", goos)
		}
		entries, _ := os.ReadDir(paths.CloudflaredDir())
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				t.Errorf("%s: left %s behind", goos, e.Name())
			}
		}
		// Installed: no network at all the second time.
		before := atomic.LoadInt32(downloads)
		releasesAPI = "http://127.0.0.1:1/unreachable"
		if exe2, err := ensureCloudflared(context.Background(), paths, goos, "amd64", nil); err != nil || exe2 != exe {
			t.Fatalf("%s: second call %q %v", goos, exe2, err)
		}
		if atomic.LoadInt32(downloads) != before {
			t.Fatalf("%s: downloaded again", goos)
		}
		_, downloads = fakeGitHub(t, map[string][]byte{
			"cloudflared-darwin-arm64.tgz":  tgz(t, "cloudflared", bin),
			"cloudflared-windows-amd64.exe": bin,
		}, nil)
	}
}

func TestEnsureCloudflaredRefusesBadDigest(t *testing.T) {
	bin := tgz(t, "cloudflared", []byte("evil"))
	for name, d := range map[string]string{
		"wrong":   digest([]byte("something else")),
		"missing": "",
		"md5":     "md5:abcd",
	} {
		fakeGitHub(t, map[string][]byte{"cloudflared-darwin-arm64.tgz": bin}, map[string]string{"cloudflared-darwin-arm64.tgz": d})
		paths := testPaths(t)
		if _, err := ensureCloudflared(context.Background(), paths, "darwin", "arm64", nil); err == nil {
			t.Fatalf("%s digest accepted", name)
		}
		if _, err := os.Stat(cloudflaredPath(paths, "darwin")); err == nil {
			t.Fatalf("%s digest: binary installed", name)
		}
		entries, _ := os.ReadDir(paths.CloudflaredDir())
		if len(entries) != 0 {
			t.Fatalf("%s digest: left %d entries", name, len(entries))
		}
	}
	// A tarball without the binary.
	other := tgz(t, "README", []byte("x"))
	fakeGitHub(t, map[string][]byte{"cloudflared-darwin-arm64.tgz": other}, nil)
	if _, err := ensureCloudflared(context.Background(), testPaths(t), "darwin", "arm64", nil); err == nil {
		t.Fatal("installed a tarball without cloudflared")
	}
}
