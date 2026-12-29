package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newPair(t *testing.T) keyPair {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return keyPair{
		cert: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert}),
		key:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}),
	}
}

func TestCertificate(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	c := &certificate{
		certFile: filepath.Join(source, "cert.pem"), keyFile: filepath.Join(source, "key.pem"),
		target: target, owner: os.Getuid(),
	}
	put := func(name string, content []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(source, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(step string, wantChanged, wantError bool, want keyPair) {
		t.Helper()
		changed, err := c.refresh()
		if changed != wantChanged || (err != nil) != wantError {
			t.Errorf("%s: changed %v, error %v", step, changed, err)
		}
		cert, _ := os.ReadFile(filepath.Join(target, "fullchain.pem"))
		key, _ := os.ReadFile(filepath.Join(target, "privkey.pem"))
		if !bytes.Equal(cert, want.cert) || !bytes.Equal(key, want.key) {
			t.Errorf("%s: Caddy has the wrong files", step)
		}
	}
	first, second := newPair(t), newPair(t)

	expect("no files", false, true, keyPair{})
	expect("no files, second look", false, false, keyPair{})
	put("cert.pem", first.cert)
	put("key.pem", first.key)
	expect("first certificate", true, false, first)
	expect("no change", false, false, first)
	put("cert.pem", second.cert)
	expect("half a renewal", false, true, first)
	expect("half a renewal, second look", false, false, first)
	put("key.pem", second.key)
	expect("complete renewal", true, false, second)
	put("cert.pem", []byte("no certificate"))
	expect("wrong file", false, true, second)
	put("cert.pem", second.cert)
	expect("good file again", false, false, second)
	c.retry()
	expect("next try after a problem in Caddy", true, false, second)

	info, err := os.Stat(filepath.Join(target, "privkey.pem"))
	if err != nil || info.Mode().Perm() != 0o400 {
		t.Errorf("wrong mode of the key: %v, %v", info, err)
	}
}
