package httpserver

import (
	"bytes"
	"crypto"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"os"
	"strings"
	"time"
)

// ServerTLSFiles specifies a static key pair. ClientCAFile requires an
// explicit verifying ClientAuth policy, and vice versa.
type ServerTLSFiles struct {
	CertFile, KeyFile string
	ClientCAFile      string
	ClientAuth        tls.ClientAuthType
}

// ServerTLS loads a server identity and optional client trust roots.
func ServerTLS(files ServerTLSFiles) (*tls.Config, error) {
	cert, err := loadPair(files.CertFile, files.KeyFile)
	if err != nil {
		return nil, err
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}, ClientAuth: files.ClientAuth}
	if files.ClientCAFile != "" {
		if cfg.ClientCAs, err = loadCA(files.ClientCAFile); err != nil {
			return nil, err
		}
	}
	if err = validateTLS(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// ClientTLSFiles specifies a verified server name and an optional client
// identity. An explicit CA file replaces the system roots.
type ClientTLSFiles struct {
	ServerName, CAFile string
	CertFile, KeyFile  string
}

// ClientTLS builds a client configuration with hostname verification enabled.
func ClientTLS(files ClientTLSFiles) (*tls.Config, error) {
	if files.ServerName == "" || strings.ContainsAny(files.ServerName, " \t\r\n/") {
		return nil, ErrTLS
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: files.ServerName}
	if files.CAFile != "" {
		pool, err := loadCA(files.CAFile)
		if err != nil {
			return nil, err
		}
		cfg.RootCAs = pool
	}
	if files.CertFile != "" || files.KeyFile != "" {
		pair, err := loadPair(files.CertFile, files.KeyFile)
		if err != nil {
			return nil, err
		}
		if !validPair(pair, x509.ExtKeyUsageClientAuth) {
			return nil, ErrTLS
		}
		cfg.Certificates = []tls.Certificate{pair}
	}
	return cfg, nil
}

// trustedFile limits a single configuration file to 4 MiB.
func trustedFile(name string) ([]byte, error) {
	if name == "" {
		return nil, ErrTLS
	}
	file, err := os.Open(name)
	if err != nil {
		var pe *os.PathError
		if errors.As(err, &pe) {
			return nil, errors.Join(ErrTLS, pe.Err)
		}
		return nil, ErrTLS
	}
	b, err := io.ReadAll(io.LimitReader(file, (4<<20)+1))
	if closeErr := file.Close(); err != nil || closeErr != nil || len(b) > 4<<20 {
		return nil, ErrTLS
	}
	return b, nil
}

func loadPair(certFile, keyFile string) (tls.Certificate, error) {
	cert, err := trustedFile(certFile)
	if err != nil {
		return tls.Certificate{}, err
	}
	key, err := trustedFile(keyFile)
	if err != nil {
		return tls.Certificate{}, err
	}
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		return tls.Certificate{}, ErrTLS
	}
	return pair, nil
}

func loadCA(file string) (*x509.CertPool, error) {
	input, err := trustedFile(file)
	if err != nil {
		return nil, err
	}
	input = bytes.TrimSpace(input)
	if len(input) == 0 {
		return nil, ErrTLS
	}
	pool := x509.NewCertPool()
	now := time.Now()
	for len(input) > 0 {
		// Decode only the current block. pem.Decode otherwise skips malformed
		// prefixes and may silently accept a later valid certificate.
		const begin = "-----BEGIN CERTIFICATE-----"
		const end = "-----END CERTIFICATE-----"
		if !bytes.HasPrefix(input, []byte(begin)) {
			return nil, ErrTLS
		}
		i := bytes.Index(input, []byte(end))
		if i < len(begin) || bytes.Contains(input[len(begin):i], []byte("-----BEGIN")) {
			return nil, ErrTLS
		}
		block, rest := pem.Decode(input[:i+len(end)])
		if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 || len(rest) != 0 {
			return nil, ErrTLS
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil || !cert.IsCA || !cert.BasicConstraintsValid || now.Before(cert.NotBefore) || now.After(cert.NotAfter) ||
			cert.KeyUsage != 0 && cert.KeyUsage&x509.KeyUsageCertSign == 0 {
			return nil, ErrTLS
		}
		pool.AddCert(cert)
		input = bytes.TrimSpace(input[i+len(end):])
	}
	return pool, nil
}

func validateTLS(cfg *tls.Config) error {
	//nolint:staticcheck // Reject legacy certificate overrides that bypass the validated chains.
	if cfg.NameToCertificate != nil {
		return ErrTLS
	}
	if len(cfg.Certificates) == 0 || cfg.GetCertificate != nil || cfg.GetConfigForClient != nil ||
		cfg.InsecureSkipVerify || cfg.MinVersion != 0 && cfg.MinVersion != tls.VersionTLS12 && cfg.MinVersion != tls.VersionTLS13 ||
		cfg.MaxVersion != 0 && (cfg.MaxVersion < cfg.MinVersion || cfg.MaxVersion != tls.VersionTLS12 && cfg.MaxVersion != tls.VersionTLS13) {
		return ErrTLS
	}
	switch cfg.ClientAuth {
	case tls.NoClientCert:
		if cfg.ClientCAs != nil {
			return ErrTLS
		}
	case tls.VerifyClientCertIfGiven, tls.RequireAndVerifyClientCert:
		if cfg.ClientCAs == nil || cfg.ClientCAs.Equal(x509.NewCertPool()) {
			return ErrTLS
		}
	default:
		return ErrTLS
	}
	for _, pair := range cfg.Certificates {
		if !validPair(pair, x509.ExtKeyUsageServerAuth) {
			return ErrTLS
		}
	}
	return nil
}

func validPair(pair tls.Certificate, purpose x509.ExtKeyUsage) bool {
	signer, ok := pair.PrivateKey.(crypto.Signer)
	if len(pair.Certificate) == 0 || !ok || nilValue(signer) {
		return false
	}
	now := time.Now()
	var prev *x509.Certificate
	for _, der := range pair.Certificate {
		cert, err := x509.ParseCertificate(der)
		if err != nil || now.Before(cert.NotBefore) || now.After(cert.NotAfter) {
			return false
		}
		if prev == nil {
			if pair.Leaf != nil && !pair.Leaf.Equal(cert) {
				return false
			}
			pub, err := x509.MarshalPKIXPublicKey(signer.Public())
			if err != nil || !bytes.Equal(pub, cert.RawSubjectPublicKeyInfo) {
				return false
			}
			permitted := len(cert.ExtKeyUsage) == 0 && len(cert.UnknownExtKeyUsage) == 0
			for _, usage := range cert.ExtKeyUsage {
				if usage == x509.ExtKeyUsageAny || usage == purpose {
					permitted = true
				}
			}
			if !permitted {
				return false
			}
		} else if prev.CheckSignatureFrom(cert) != nil {
			return false
		}
		prev = cert
	}
	return true
}
