package boxchannel

import (
	"crypto/tls"
	"io"
)

func loadOrCreateMasterKey(_ string) ([]byte, error) { return nil, nil }

func loadTLSIdentity(_, _, _, _ string) (tls.Certificate, error) { return tls.Certificate{}, nil }

func randomBootID(_ io.Reader) (string, error) { return "", nil }
