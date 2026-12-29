package main

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"os"
	"path/filepath"
)

// keyPair is the content of the certificate file and the key file.
type keyPair struct{ cert, key []byte }

func (p keyPair) equal(other keyPair) bool {
	return bytes.Equal(p.cert, other.cert) && bytes.Equal(p.key, other.key)
}

// certificate copies the certificate of Home Assistant for Caddy, because only
// root can read the original key.
type certificate struct {
	certFile, keyFile string
	target            string
	owner             int
	loaded, rejected  keyPair
}

// refresh copies the files if they changed. It returns true if Caddy must load
// them. During a renewal, the files can change one after the other, so refresh
// copies them only if they belong together. It returns an error once for each
// new content that is not usable.
func (c *certificate) refresh() (bool, error) {
	current, err := c.read()
	if err == nil {
		if current.equal(c.loaded) {
			return false, nil
		}
		_, err = tls.X509KeyPair(current.cert, current.key)
	}
	if err != nil {
		if c.rejected.equal(current) && c.rejected.cert != nil {
			return false, nil
		}
		c.rejected = keyPair{cert: append([]byte{}, current.cert...), key: current.key}
		return false, fmt.Errorf("the files %s and %s are missing, not valid, or do not belong together: %w",
			c.certFile, c.keyFile, err)
	}
	if err := c.write("fullchain.pem", current.cert); err != nil {
		return false, err
	}
	if err := c.write("privkey.pem", current.key); err != nil {
		return false, err
	}
	c.loaded, c.rejected = current, keyPair{}
	return true, nil
}

// retry lets the next refresh copy the files again.
func (c *certificate) retry() { c.loaded = keyPair{} }

func (c *certificate) read() (keyPair, error) {
	cert, err := os.ReadFile(c.certFile)
	if err != nil {
		return keyPair{}, err
	}
	key, err := os.ReadFile(c.keyFile)
	if err != nil {
		return keyPair{}, err
	}
	return keyPair{cert: cert, key: key}, nil
}

func (c *certificate) write(name string, content []byte) error {
	path := filepath.Join(c.target, name)
	temporary := path + ".new"
	if err := os.RemoveAll(temporary); err != nil {
		return err
	}
	if err := os.WriteFile(temporary, content, 0o400); err != nil {
		return err
	}
	if err := os.Chown(temporary, c.owner, c.owner); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}
