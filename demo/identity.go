package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"time"
)

type identity struct {
	server  *tls.Config
	devices map[string]tls.Certificate
	permits map[[32]byte]string
	roots   *x509.CertPool
	ca      []byte
}

func must[T any](x T, e error) T {
	if e != nil {
		panic(e)
	}
	return x
}
func newIdentity() *identity {
	now := time.Now()
	key := func() *ecdsa.PrivateKey { return must(ecdsa.GenerateKey(elliptic.P256(), rand.Reader)) }
	tmpl := func(n string) *x509.Certificate {
		return &x509.Certificate{SerialNumber: must(rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))), Subject: pkix.Name{CommonName: n}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(24 * time.Hour), BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature}
	}
	root := tmpl("VVM lab ephemeral CA")
	root.IsCA = true
	root.KeyUsage = x509.KeyUsageCertSign
	signer := key()
	root = must(x509.ParseCertificate(must(x509.CreateCertificate(rand.Reader, root, root, &signer.PublicKey, signer))))
	i := &identity{devices: map[string]tls.Certificate{}, permits: map[[32]byte]string{}, roots: x509.NewCertPool(), ca: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: root.Raw})}
	i.roots.AddCert(root)
	issue := func(name string, server bool) tls.Certificate {
		leaf, k := tmpl(name), key()
		if server {
			leaf.IPAddresses = []net.IP{net.IPv4(127, 0, 0, 1)}
			leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		} else {
			leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
		}
		der := must(x509.CreateCertificate(rand.Reader, leaf, root, &k.PublicKey, signer))
		return tls.Certificate{Leaf: must(x509.ParseCertificate(der)), PrivateKey: k, Certificate: [][]byte{der}}
	}
	i.server = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{issue("loopback", true)}, ClientCAs: i.roots, ClientAuth: tls.RequireAndVerifyClientCert}
	for n, b := range map[string]string{"console": "*", "phone": "6002", "tablet": "6002", "other": "6003", "first": "6001"} {
		d := issue(n, false)
		i.devices[n] = d
		i.permits[sha256.Sum256(d.Leaf.Raw)] = b
	}
	return i
}
func (i *identity) client(name string) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: i.roots, Certificates: []tls.Certificate{i.devices[name]}}
}
