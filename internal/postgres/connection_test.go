package postgres

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"pg-mcp/internal/config"
)

func TestConnectionReason(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&pgconn.PgError{Code: "28P01", Message: "secret"}, "invalid password (SQLSTATE 28P01)"},
		{&pgconn.PgError{Code: "28000"}, "authorization rejected (SQLSTATE 28000), check pg_hba.conf"},
		{&pgconn.PgError{Code: "3D000"}, "database does not exist (SQLSTATE 3D000)"},
		{&pgconn.PgError{Code: "53300"}, "too many connections (SQLSTATE 53300)"},
		{&pgconn.PgError{Code: "secret"}, "PostgreSQL rejected connection"},
		{&net.DNSError{Name: "secret"}, "hostname lookup failed"},
		{syscall.EHOSTUNREACH, "network or host unreachable"},
		{context.DeadlineExceeded, "connection timed out"},
		{context.Canceled, "connection canceled"},
		{&tls.CertificateVerificationError{Err: x509.HostnameError{Host: "secret", Certificate: &x509.Certificate{}}}, "TLS certificate hostname mismatch"},
		{&tls.CertificateVerificationError{Err: errors.New("secret")}, "TLS certificate verification failed"},
		{errors.New("server refused TLS connection"), "server refused TLS connection"},
		{errors.New("secret"), "unknown connection error"},
	} {
		if got := connectionReason(fmt.Errorf("secret: %w", tc.err)); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}

func TestQueryConnectionRefused(t *testing.T) {
	db, err := New("postgresql://reader:secret@127.0.0.1/reports?sslmode=disable", config.Server{
		QueryTimeout: time.Second, MaxConcurrentQueries: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	db.conn.DialFunc = func(context.Context, string, string) (net.Conn, error) {
		return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
	}
	_, err = db.Query(t.Context(), "SELECT 1")
	var connErr *ConnectionError
	if !errors.As(err, &connErr) || connErr.Reason != "connection refused" || err.Error() != "database connection failed" {
		t.Errorf("unexpected connection error: %#v", err)
	}
}
