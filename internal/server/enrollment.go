package server

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"math/big"
	"path/filepath"
	"time"

	"github.com/ThomasHeinThura/gridhelm/internal/store"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

type Enrollment struct {
	pb.UnimplementedEnrollmentServer
	db     store.Store
	ca     *x509.Certificate
	signer crypto.Signer
}

func LoadEnrollment(dir string, db store.Store) (*Enrollment, *tls.Config, error) {
	ca, err := tls.LoadX509KeyPair(filepath.Join(dir, "ca.crt"), filepath.Join(dir, "ca.key"))
	if err != nil {
		return nil, nil, err
	}
	signer, ok := ca.PrivateKey.(crypto.Signer)
	if !ok || !ca.Leaf.IsCA || ca.Leaf.KeyUsage&x509.KeyUsageCertSign == 0 {
		return nil, nil, errors.New("invalid enrollment CA")
	}
	server, err := tls.LoadX509KeyPair(filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key"))
	if err != nil {
		return nil, nil, err
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca.Leaf)
	return &Enrollment{db: db, ca: ca.Leaf, signer: signer}, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{server}, ClientAuth: tls.VerifyClientCertIfGiven, ClientCAs: roots}, nil
}
func (e *Enrollment) Join(ctx context.Context, r *pb.JoinRequest) (*pb.JoinReply, error) {
	if !nodeNamePattern.MatchString(r.Node) || len(r.Token) < 32 || len(r.Token) > 256 || len(r.CsrDer) > 8192 {
		return nil, status.Error(codes.InvalidArgument, "invalid join request")
	}
	csr, err := x509.ParseCertificateRequest(r.CsrDer)
	if err != nil || csr.CheckSignature() != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid CSR")
	}
	now := time.Now()
	expires := now.Add(24 * time.Hour)
	if e.ca.NotAfter.Before(expires) {
		expires = e.ca.NotAfter
	}
	if now.Before(e.ca.NotBefore) || !expires.After(now) {
		return nil, status.Error(codes.Unavailable, "enrollment CA is outside validity")
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	tmpl := x509.Certificate{SerialNumber: serial, NotBefore: now.Add(-time.Minute), NotAfter: expires, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	tmpl.Subject.CommonName = r.Node
	cert, err := x509.CreateCertificate(rand.Reader, &tmpl, e.ca, csr.PublicKey, e.signer)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "unsupported worker key")
	}
	tx, err := e.db.Pool.Begin(ctx)
	if err != nil {
		return nil, status.Error(codes.Unavailable, "enrollment store unavailable")
	}
	defer tx.Rollback(ctx)
	hash := sha256.Sum256([]byte(r.Token))
	tag, err := tx.Exec(ctx, "DELETE FROM agent_join_tokens WHERE token_hash=$1 AND node=$2 AND expires_at>clock_timestamp()", hash[:], r.Node)
	if err != nil {
		return nil, status.Error(codes.Unavailable, "join store unavailable")
	}
	if tag.RowsAffected() != 1 {
		return nil, status.Error(codes.PermissionDenied, "join token refused")
	}
	fingerprint := sha256.Sum256(cert)
	if _, err = tx.Exec(ctx, "INSERT INTO agent_certificates(node,fingerprint) VALUES($1,$2) ON CONFLICT(node) DO UPDATE SET fingerprint=excluded.fingerprint", r.Node, fingerprint[:]); err != nil {
		return nil, status.Error(codes.Unavailable, "join store unavailable")
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, status.Error(codes.Unavailable, "join result uncertain")
	}
	return &pb.JoinReply{CertificateDer: cert}, nil
}
func (e *Enrollment) Authorize(ctx context.Context, node string) error {
	p, ok := peer.FromContext(ctx)
	if !ok {
		return status.Error(codes.Unauthenticated, "worker certificate required")
	}
	info, ok := p.AuthInfo.(credentials.TLSInfo)
	if !ok || len(info.State.VerifiedChains) == 0 {
		return status.Error(codes.Unauthenticated, "worker certificate required")
	}
	cert := info.State.VerifiedChains[0][0]
	now := time.Now()
	if cert.Subject.CommonName != node || !now.Before(cert.NotAfter) || now.Before(cert.NotBefore) {
		return status.Error(codes.PermissionDenied, "invalid worker identity")
	}
	hash := sha256.Sum256(cert.Raw)
	var active bool
	err := e.db.Pool.QueryRow(ctx, "SELECT EXISTS(SELECT FROM agent_certificates WHERE node=$1 AND fingerprint=$2)", node, hash[:]).Scan(&active)
	if err != nil {
		return status.Error(codes.Unavailable, "identity store unavailable")
	}
	if !active {
		return status.Error(codes.PermissionDenied, "worker certificate revoked")
	}
	return nil
}
