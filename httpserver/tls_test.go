package httpserver_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/norastack/gobase/httpserver"
)

type identity struct {
	cert             *x509.Certificate
	key              ed25519.PrivateKey
	pubFile, keyFile string
	pem              []byte
}

func file(t *testing.T, data []byte) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "fixture.pem")
	if err := os.WriteFile(name, data, 0600); err != nil {
		t.Fatal(err)
	}
	return name
}

func generate(t *testing.T, ca *identity, usage x509.ExtKeyUsage) *identity {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(int64(1 + usage)), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	if ca == nil {
		template.IsCA = true
		template.BasicConstraintsValid = true
		template.KeyUsage |= x509.KeyUsageCertSign
		ca = &identity{cert: template, key: priv}
	} else {
		template.ExtKeyUsage = []x509.ExtKeyUsage{usage}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca.cert, pub, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	pk, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	b := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	key := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pk})
	return &identity{cert, priv, file(t, b), file(t, key), b}
}

func TestTLSValidation(t *testing.T) {
	ca := generate(t, nil, 0)
	server := generate(t, ca, x509.ExtKeyUsageServerAuth)
	other := generate(t, ca, x509.ExtKeyUsageClientAuth)
	for _, f := range []httpserver.ServerTLSFiles{
		{}, {CertFile: server.pubFile, KeyFile: other.keyFile},
		{CertFile: other.pubFile, KeyFile: other.keyFile},
		{CertFile: server.pubFile, KeyFile: server.keyFile, ClientAuth: tls.RequireAndVerifyClientCert},
		{CertFile: server.pubFile, KeyFile: server.keyFile, ClientCAFile: ca.pubFile},
	} {
		if _, err := httpserver.ServerTLS(f); !errors.Is(err, httpserver.ErrTLS) {
			t.Fatal(err)
		}
	}
	for _, data := range [][]byte{nil, server.pem, []byte("garbage"), append([]byte("-----BEGIN CERTIFICATE-----\ninvalid\n"), ca.pem...), append([]byte(string(ca.pem)), []byte("trailing")...)} {
		if _, err := httpserver.ClientTLS(httpserver.ClientTLSFiles{ServerName: "example.invalid", CAFile: file(t, data)}); !errors.Is(err, httpserver.ErrTLS) {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "absent")
	if _, err := httpserver.ClientTLS(httpserver.ClientTLSFiles{ServerName: "example.invalid", CAFile: path}); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if _, err := httpserver.ClientTLS(httpserver.ClientTLSFiles{}); !errors.Is(err, httpserver.ErrTLS) {
		t.Fatal(err)
	}
	if _, err := httpserver.ClientTLS(httpserver.ClientTLSFiles{ServerName: "example.invalid", CertFile: server.pubFile, KeyFile: server.keyFile}); !errors.Is(err, httpserver.ErrTLS) {
		t.Fatal(err)
	}
	a, err := tls.LoadX509KeyPair(server.pubFile, server.keyFile)
	if err != nil {
		t.Fatal(err)
	}
	bad := a
	bad.PrivateKey = other.key
	for _, cfg := range []*tls.Config{
		{}, {Certificates: []tls.Certificate{bad}},
		{Certificates: []tls.Certificate{a}, MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS12},
		{Certificates: []tls.Certificate{a}, ClientAuth: tls.RequestClientCert},
		{Certificates: []tls.Certificate{a}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: x509.NewCertPool()},
	} {
		s := config()
		s.TLSConfig = cfg
		if _, err := httpserver.New(s, "tcp4"); !errors.Is(err, httpserver.ErrTLS) {
			t.Fatal(err)
		}
	}
}

func TestMutualTLS(t *testing.T) {
	ca := generate(t, nil, 0)
	wrong := generate(t, nil, 0)
	server := generate(t, ca, x509.ExtKeyUsageServerAuth)
	client := generate(t, ca, x509.ExtKeyUsageClientAuth)
	caFile := file(t, append(wrong.pem, ca.pem...))
	for _, mode := range []tls.ClientAuthType{tls.VerifyClientCertIfGiven, tls.RequireAndVerifyClientCert} {
		cfg, err := httpserver.ServerTLS(httpserver.ServerTLSFiles{CertFile: server.pubFile, KeyFile: server.keyFile, ClientCAFile: caFile, ClientAuth: mode})
		if err != nil {
			t.Fatal(err)
		}
		s := config()
		s.TLSConfig = cfg
		e := endpoint(t, s)
		if err := e.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		request := func(f httpserver.ClientTLSFiles) error {
			c, err := httpserver.ClientTLS(f)
			if err != nil {
				t.Fatal(err)
			}
			httpClient := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{TLSClientConfig: c, DisableKeepAlives: true}}
			r, err := httpClient.Get("https://" + e.Addr())
			if err == nil {
				err = r.Body.Close()
			}
			return err
		}
		f := httpserver.ClientTLSFiles{ServerName: "127.0.0.1", CAFile: caFile}
		err = request(f)
		if (err == nil) != (mode == tls.VerifyClientCertIfGiven) {
			t.Fatal(mode, err)
		}
		f.CertFile, f.KeyFile = client.pubFile, client.keyFile
		if err = request(f); err != nil {
			t.Fatal(err)
		}
		f.CAFile = wrong.pubFile
		var unknown x509.UnknownAuthorityError
		if !errors.As(request(f), &unknown) {
			t.Fatal("untrusted peer accepted")
		}
		if err = e.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}
