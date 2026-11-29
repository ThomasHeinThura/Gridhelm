package agent

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func workerCredentials(ctx context.Context, dir, addr, node string) (credentials.TransportCredentials, error) {
	ca, err := os.ReadFile(filepath.Join(dir, "ca.crt"))
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("invalid worker trust store")
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots}
	certPath := filepath.Join(dir, "client.crt")
	keyPath := filepath.Join(dir, "client.key")
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err == nil && time.Now().Before(pair.Leaf.NotAfter) {
		cfg.Certificates = []tls.Certificate{pair}
		return credentials.NewTLS(cfg), nil
	}
	token, err := os.ReadFile(filepath.Join(dir, "join.token"))
	if err != nil {
		return nil, errors.New("a valid client certificate or join.token is required")
	}
	keyPEM, err := os.ReadFile(keyPath)
	if errors.Is(err, os.ErrNotExist) {
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			return nil, err
		}
		keyPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
		f, err := os.OpenFile(keyPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return nil, err
		}
		_, err = f.Write(keyPEM)
		closed := f.Close()
		if err != nil {
			return nil, err
		}
		if closed != nil {
			return nil, closed
		}
	} else if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(keyPEM)
	if block == nil {
		return nil, errors.New("invalid worker private key")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		return nil, err
	}
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(credentials.NewTLS(cfg.Clone())))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	call, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	reply, err := pb.NewEnrollmentClient(conn).Join(call, &pb.JoinRequest{Node: node, Token: strings.TrimSpace(string(token)), CsrDer: csr}, grpc.WaitForReady(true))
	if err != nil {
		return nil, err
	}
	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: reply.CertificateDer})
	pair, err = tls.X509KeyPair(data, keyPEM)
	if err != nil {
		return nil, err
	}
	if pair.Leaf.Subject.CommonName != node {
		return nil, errors.New("enrolled node identity mismatch")
	}
	if _, err = pair.Leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(dir, ".client-cert-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	closed := tmp.Close()
	if err != nil {
		return nil, err
	}
	if closed != nil {
		return nil, closed
	}
	if err = os.Rename(tmp.Name(), certPath); err != nil {
		return nil, err
	}
	cfg.Certificates = []tls.Certificate{pair}
	return credentials.NewTLS(cfg), nil
}
