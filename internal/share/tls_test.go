package share

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// testCA mints a CA and a leaf for host, like Caddy's local CA.
func testCA(t *testing.T, host string) (rootPEM []byte, leaf tls.Certificate) {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test Local CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(caDER)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: host}, DNSNames: []string{host},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}),
		tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// sandboxCA puts root where caddy.RootCertPath looks, under a temp
// XDG_DATA_HOME.
func sandboxCA(t *testing.T, root []byte) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	p := filepath.Join(dir, "caddy", "pki", "authorities", "local", "root.crt")
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, root, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestHTTPSUpstreamVerifiedAgainstLocalCA(t *testing.T) {
	root, leaf := testCA(t, "shop.test")
	var sni string
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sni = r.TLS.ServerName
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, "host="+r.Host+" proto="+r.Header.Get("X-Forwarded-Proto")+" https://shop.test/x")
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{leaf}}
	srv.StartTLS()
	defer srv.Close()

	sandboxCA(t, root)
	opts := Options{Site: "shop", SiteHost: "shop.test", Secure: true, Upstream: strings.TrimPrefix(srv.URL, "https://"),
		Password: testPW, Expires: time.Now().Add(time.Hour)}
	g, err := NewGate(opts)
	if err != nil {
		t.Fatal(err)
	}
	g.failDelay, g.logf = 0, t.Logf
	g.SetPublicURL("https://" + testPublic)
	c := login(t, g)
	w := get(g, "/", c)
	if w.Code != http.StatusOK || w.Body.String() != "host=shop.test proto=https https://"+testPublic+"/x" || sni != "shop.test" {
		t.Fatalf("%d %q sni=%q", w.Code, w.Body, sni)
	}

	// A certificate from any other CA is refused, not skipped.
	other, _ := testCA(t, "shop.test")
	sandboxCA(t, other)
	g2, err := NewGate(opts)
	if err != nil {
		t.Fatal(err)
	}
	g2.failDelay, g2.logf = 0, t.Logf
	g2.SetPublicURL("https://" + testPublic)
	if w := get(g2, "/", login(t, g2)); w.Code != http.StatusBadGateway {
		t.Fatalf("foreign certificate accepted: %d", w.Code)
	}

	// No CA file: refuse to start rather than fall back to no checking.
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	if _, err := NewGate(opts); err == nil {
		t.Fatal("started an HTTPS share without the CA")
	}
}
