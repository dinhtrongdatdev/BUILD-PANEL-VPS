// Package acme obtains and renews certificates from Let's Encrypt with the
// HTTP-01 challenge, through the webroot every site serves at
// /.well-known/acme-challenge/.
//
// Leaf keys are RSA-2048, so Let's Encrypt issues them from its RSA
// intermediates (YR1 or YR2 in the 2026 hierarchy; which one is Let's
// Encrypt's choice). Renewal follows ACME Renewal Information (RFC 9773)
// when the CA offers it, and otherwise starts once a third of the
// certificate's lifetime is left, whatever that lifetime is.
package acme

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/go-acme/lego/v5/acme"
	"github.com/go-acme/lego/v5/acme/api"
	"github.com/go-acme/lego/v5/certcrypto"
	"github.com/go-acme/lego/v5/certificate"
	"github.com/go-acme/lego/v5/challenge/http01"
	"github.com/go-acme/lego/v5/lego"
	"github.com/go-acme/lego/v5/registration"
)

// LetsEncrypt is the production directory.
const LetsEncrypt = lego.DirectoryURLLetsEncrypt

// Manager talks to one ACME CA with one account.
type Manager struct {
	// Dir keeps the account key and registration (root only).
	Dir string
	// Webroot is served by nginx at /.well-known/acme-challenge/.
	Webroot string
	DirURL  string
	UA      string
	client  *http.Client
	mu      sync.Mutex // one conversation with the CA at a time
}

// New returns a manager for Let's Encrypt. For tests, VPANEL_ACME_DIR (an
// https URL) points at another CA and VPANEL_ACME_CA adds a root it is
// served with; only root can set either in the core's environment.
func New(dir, webroot, ua string) *Manager {
	m := &Manager{Dir: dir, Webroot: webroot, DirURL: LetsEncrypt, UA: ua}
	if u := os.Getenv("VPANEL_ACME_DIR"); strings.HasPrefix(u, "https://") {
		m.DirURL = u
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if p := os.Getenv("VPANEL_ACME_CA"); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			pool, err := x509.SystemCertPool()
			if err != nil || pool == nil {
				pool = x509.NewCertPool()
			}
			pool.AppendCertsFromPEM(b)
			tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
		}
	}
	m.client = &http.Client{Timeout: 2 * time.Minute, Transport: tr}
	return m
}

// Production reports whether this is the real Let's Encrypt.
func (m *Manager) Production() bool { return m.DirURL == LetsEncrypt }

type user struct {
	email string
	reg   *acme.ExtendedAccount
	key   crypto.Signer
}

func (u *user) GetEmail() string                       { return u.email }
func (u *user) GetRegistration() *acme.ExtendedAccount { return u.reg }
func (u *user) GetPrivateKey() crypto.Signer           { return u.key }

func (m *Manager) keyPath() string { return filepath.Join(m.Dir, "account.key") }

// regPath: an account is per CA.
func (m *Manager) regPath() string {
	h := sha256.Sum256([]byte(m.DirURL))
	return filepath.Join(m.Dir, "account-"+hex.EncodeToString(h[:6])+".json")
}

func (m *Manager) loadKey() (crypto.Signer, error) {
	if b, err := os.ReadFile(m.keyPath()); err == nil {
		blk, _ := pem.Decode(b)
		if blk == nil {
			return nil, errors.New("khóa tài khoản ACME hỏng")
		}
		k, err := x509.ParseECPrivateKey(blk.Bytes)
		if err != nil {
			return nil, err
		}
		return k, nil
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(m.keyPath(), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		return nil, err
	}
	return k, nil
}

// client returns a lego client for the account, registering it first if
// needed. Registering means agreeing to the CA's terms of service; the
// panel asks the administrator before the first certificate.
func (m *Manager) legoClient(ctx context.Context, email string) (*lego.Client, error) {
	key, err := m.loadKey()
	if err != nil {
		return nil, err
	}
	u := &user{email: email, key: key}
	if b, err := os.ReadFile(m.regPath()); err == nil {
		var reg acme.ExtendedAccount
		if json.Unmarshal(b, &reg) == nil && reg.Location != "" {
			u.reg = &reg
		}
	}
	cfg := lego.NewConfig(u)
	cfg.CADirURL = m.DirURL
	cfg.UserAgent = m.UA
	cfg.HTTPClient = m.client
	c, err := lego.NewClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("kết nối máy chủ cấp chứng chỉ: %w", err)
	}
	if u.reg == nil {
		reg, err := c.Registration.Register(ctx, registration.RegisterOptions{TermsOfServiceAgreed: true})
		if err != nil {
			return nil, fmt.Errorf("đăng ký tài khoản ACME: %w", err)
		}
		if b, err := json.Marshal(reg); err == nil {
			_ = os.WriteFile(m.regPath(), b, 0o600)
		}
		u.reg = reg
		// Recreate the client so it signs with the account's URL.
		if c, err = lego.NewClient(cfg); err != nil {
			return nil, err
		}
	}
	if err := c.Challenge.SetHTTP01Provider(webroot{m.Webroot}); err != nil {
		return nil, err
	}
	return c, nil
}

// webroot is lego's webroot provider, with permissions nginx's workers can
// read whatever umask the core runs with.
type webroot struct{ path string }

func (w webroot) Present(_ context.Context, _, token, keyAuth string) error {
	p := filepath.Join(w.path, http01.ChallengePath(token))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	for d := filepath.Dir(p); strings.HasPrefix(d, w.path) && d != w.path; d = filepath.Dir(d) {
		_ = os.Chmod(d, 0o755)
	}
	if err := os.WriteFile(p, []byte(keyAuth), 0o644); err != nil {
		return err
	}
	return os.Chmod(p, 0o644)
}

func (w webroot) CleanUp(_ context.Context, _, token, _ string) error {
	return os.Remove(filepath.Join(w.path, http01.ChallengePath(token)))
}

// Issued is a new certificate: Cert is the PEM chain (leaf first), Key the
// PEM private key.
type Issued struct {
	Cert []byte
	Key  []byte
	Info Info
}

// Obtain gets a certificate for domains. replaces is the ARI identifier of
// the certificate it renews ("" for a first certificate).
func (m *Manager) Obtain(ctx context.Context, domains []string, email, replaces string) (*Issued, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, err := m.legoClient(ctx, email)
	if err != nil {
		return nil, err
	}
	res, err := c.Certificate.Obtain(ctx, certificate.ObtainRequest{
		Domains:        domains,
		KeyType:        certcrypto.RSA2048,
		Bundle:         true,
		ReplacesCertID: replaces,
	})
	if err != nil {
		return nil, explain(err)
	}
	info, err := ParseInfo(res.Certificate)
	if err != nil {
		return nil, err
	}
	return &Issued{Cert: res.Certificate, Key: res.PrivateKey, Info: info}, nil
}

// explain turns an ACME failure into what the administrator can act on.
func explain(err error) error {
	var pd *acme.ProblemDetails
	msg := err.Error()
	if errors.As(err, &pd) {
		msg = pd.Detail
		switch {
		case strings.Contains(pd.Type, "rateLimited"):
			return fmt.Errorf("Let's Encrypt đang giới hạn số lần cấp cho tên miền này, thử lại sau: %s", pd.Detail)
		case strings.Contains(pd.Type, "dns"):
			return fmt.Errorf("tên miền chưa trỏ đúng (DNS): %s", pd.Detail)
		case strings.Contains(pd.Type, "connection"), strings.Contains(pd.Type, "unauthorized"):
			return fmt.Errorf("Let's Encrypt không kiểm tra được tên miền qua port 80 (tên miền đã trỏ về IP của VPS chưa? port 80 có mở không?): %s", pd.Detail)
		}
	}
	return fmt.Errorf("không cấp được chứng chỉ: %s", msg)
}

// Info describes a certificate.
type Info struct {
	Issuer    string    `json:"issuer"` // common name of the issuing CA (YR1, YR2, E8…)
	IssuerOrg string    `json:"issuer_org"`
	Domains   []string  `json:"domains"`
	NotBefore time.Time `json:"not_before"`
	NotAfter  time.Time `json:"not_after"`
	Serial    string    `json:"serial"`
	KeyType   string    `json:"key_type"`
}

// ParseInfo reads the leaf of a PEM chain.
func ParseInfo(chain []byte) (Info, error) {
	certs, err := certcrypto.ParsePEMBundle(chain)
	if err != nil || len(certs) == 0 {
		return Info{}, errors.New("không đọc được chứng chỉ")
	}
	leaf := certs[0]
	info := Info{Issuer: leaf.Issuer.CommonName, Domains: leaf.DNSNames, NotBefore: leaf.NotBefore, NotAfter: leaf.NotAfter,
		Serial: leaf.SerialNumber.Text(16)}
	if len(leaf.Issuer.Organization) > 0 {
		info.IssuerOrg = leaf.Issuer.Organization[0]
	}
	switch k := leaf.PublicKey.(type) {
	case *ecdsa.PublicKey:
		info.KeyType = "ECDSA " + k.Curve.Params().Name
	case *rsa.PublicKey:
		info.KeyType = fmt.Sprintf("RSA %d", k.N.BitLen())
	default:
		info.KeyType = leaf.PublicKeyAlgorithm.String()
	}
	return info, nil
}

// Renewal says when a certificate should be renewed. With ARI the CA
// suggests a window; otherwise it is when a third of the lifetime is left.
// ariID is the certificate's ARI identifier ("" without ARI).
func (m *Manager) Renewal(ctx context.Context, chain []byte, email string, now time.Time) (at time.Time, ariID string, err error) {
	certs, err := certcrypto.ParsePEMBundle(chain)
	if err != nil || len(certs) == 0 {
		return now, "", errors.New("không đọc được chứng chỉ")
	}
	leaf := certs[0]
	fallback := leaf.NotAfter.Add(-leaf.NotAfter.Sub(leaf.NotBefore) / 3)
	m.mu.Lock()
	defer m.mu.Unlock()
	c, err := m.legoClient(ctx, email)
	if err != nil {
		return fallback, "", err
	}
	ri, err := c.Certificate.GetRenewalInfo(ctx, leaf)
	if err != nil {
		if errors.Is(err, api.ErrNoARI) {
			return fallback, "", nil
		}
		return fallback, "", err
	}
	id, _ := api.MakeARICertID(leaf)
	if t := ri.ShouldRenewAt(now, 13*time.Hour); t != nil {
		return *t, id, nil
	}
	// The window is further away than the next check.
	return ri.SuggestedWindow.Start, id, nil
}

// SelfSigned makes a certificate for domains, valid for a day, so nginx can
// start a site's HTTPS server before Let's Encrypt has answered.
func SelfSigned(domains []string) (cert, key []byte, err error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, _ := rand.Int(rand.Reader, bigOne128())
	tpl := &x509.Certificate{SerialNumber: serial, DNSNames: domains, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	tpl.Subject.CommonName = domains[0]
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		return nil, nil, err
	}
	kd, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd}), nil
}

func bigOne128() *big.Int { return new(big.Int).Lsh(big.NewInt(1), 128) }
