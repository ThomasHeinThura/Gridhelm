package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
	"net"
	"os"
	"testing"
	"time"
)

func TestEnrollmentRejectsAnonymous(t *testing.T) {
	if status.Code((&Enrollment{}).Authorize(t.Context(), "node")) != codes.Unauthenticated {
		t.Fatal("accepted anonymous worker")
	}
}
func TestLaptopEnrollment(t *testing.T) {
	ca := os.Getenv("GRIDHELM_TEST_AGENT_CA")
	if ca == "" {
		t.Skip("requires a local TLS control plane")
	}
	dsn := os.Getenv("GRIDHELM_TEST_DATABASE_URL")
	db, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	roots := x509.NewCertPool()
	pem, err := os.ReadFile(ca)
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		t.Fatal("invalid CA")
	}
	cfg := &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}
	dial := func(config *tls.Config) *grpc.ClientConn {
		t.Helper()
		conn, err := grpc.NewClient(net.JoinHostPort("127.0.0.1", "19094"), grpc.WithTransportCredentials(credentials.NewTLS(config)))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		return conn
	}
	raw := make([]byte, 32)
	rand.Read(raw)
	token := hex.EncodeToString(raw)
	node := "join-test-" + token[:10]
	hash := sha256.Sum256([]byte(token))
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, err = db.Exec(ctx, "INSERT INTO agent_join_tokens VALUES($1,$2,now()-interval '1 minute')", hash[:], node)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Exec(context.Background(), "DELETE FROM agent_join_tokens WHERE node=$1", node)
	defer db.Exec(context.Background(), "DELETE FROM agent_certificates WHERE node=$1", node)
	defer db.Exec(context.Background(), "DELETE FROM nodes WHERE name=$1", node)
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		t.Fatal(err)
	}
	conn := dial(cfg)
	client := pb.NewEnrollmentClient(conn)
	request := &pb.JoinRequest{Node: node, Token: token, CsrDer: csr}
	_, err = client.Join(ctx, request)
	if status.Code(err) != codes.PermissionDenied {
		t.Fatal("expired join", err)
	}
	if _, err = db.Exec(ctx, "UPDATE agent_join_tokens SET expires_at=now()+interval '5 minutes' WHERE node=$1", node); err != nil {
		t.Fatal(err)
	}
	request.Node += "x"
	_, err = client.Join(ctx, request)
	if status.Code(err) != codes.PermissionDenied {
		t.Fatal("wrong node join", err)
	}
	request.Node = node
	joined, err := client.Join(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Join(ctx, request)
	if status.Code(err) != codes.PermissionDenied {
		t.Fatal("reused join", err)
	}
	hb := &pb.Heartbeat{NodeName: node, AgentVersion: "pilot", MemoryTotalBytes: 1}
	send := func(c *grpc.ClientConn, name string) error {
		s, err := pb.NewAgentServiceClient(c).Connect(ctx)
		if err != nil {
			return err
		}
		defer s.CloseSend()
		h := &pb.Heartbeat{NodeName: name, AgentVersion: "pilot", MemoryTotalBytes: 1}
		if err = s.Send(h); err != nil {
			return err
		}
		_, err = s.Recv()
		return err
	}
	if err = send(conn, node); status.Code(err) != codes.Unauthenticated {
		t.Fatal("anonymous heartbeat", err)
	}
	tlsClient := cfg.Clone()
	tlsClient.Certificates = []tls.Certificate{{Certificate: [][]byte{joined.CertificateDer}, PrivateKey: key}}
	certConn := dial(tlsClient)
	if err = send(certConn, node+"x"); status.Code(err) != codes.PermissionDenied {
		t.Fatal("wrong certificate subject", err)
	}
	s, err := pb.NewAgentServiceClient(certConn).Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Send(hb); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Recv(); err != nil {
		t.Fatal(err)
	}
	rand.Read(raw)
	request.Token = hex.EncodeToString(raw)
	hash = sha256.Sum256([]byte(request.Token))
	if _, err = db.Exec(ctx, "INSERT INTO agent_join_tokens VALUES($1,$2,now()+interval '1 minute')", hash[:], node); err != nil {
		t.Fatal(err)
	}
	renewed, err := client.Join(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	renewedTLS := cfg.Clone()
	renewedTLS.Certificates = []tls.Certificate{{Certificate: [][]byte{renewed.CertificateDer}, PrivateKey: key}}
	current := dial(renewedTLS)
	if err := send(current, node); err != nil {
		t.Fatal("renewed certificate", err)
	}
	if err = s.Send(hb); err != nil {
		t.Fatal(err)
	}
	_, err = s.Recv()
	if status.Code(err) != codes.PermissionDenied {
		t.Fatal("revoked open stream", err)
	}
	if _, err = db.Exec(ctx, "DELETE FROM agent_certificates WHERE node=$1", node); err != nil {
		t.Fatal(err)
	}
	if err := send(current, node); status.Code(err) != codes.PermissionDenied {
		t.Fatal("revoked current certificate", err)
	}
	_, err = pb.NewLocalDockerServiceClient(current).Sync(ctx, &pb.WorkerSample{Node: node})
	if status.Code(err) != codes.PermissionDenied {
		t.Fatal("revoked worker sync", err)
	}
	_, err = pb.NewLocalDockerServiceClient(current).Activate(ctx, &pb.ActivationRequest{Node: node, DeploymentId: "12345678-1234-4234-8234-123456789abc"})
	if status.Code(err) != codes.PermissionDenied {
		t.Fatal("revoked worker activation", err)
	}
}
