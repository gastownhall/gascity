package boxchannel

import (
	"crypto/tls"
	"crypto/x509"
)

func boxTLSConfig(_ string, _ []byte, _ *x509.CertPool, _ string) (*tls.Config, error) {
	return &tls.Config{}, nil
}

func hubTLSConfig(_ tls.Certificate) *tls.Config { return &tls.Config{} }
