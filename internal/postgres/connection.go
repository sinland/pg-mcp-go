package postgres

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5/pgconn"
)

// ConnectionError keeps the diagnostic in server logs only.
type ConnectionError struct {
	Reason string
}

func (*ConnectionError) Error() string { return "database connection failed" }

// Never pass through driver messages, which can include connection parameters.
func connectionReason(err error) string {
	var pgErr *pgconn.PgError
	var dnsErr *net.DNSError
	var hostnameErr x509.HostnameError
	var certErr *tls.CertificateVerificationError
	switch {
	case errors.As(err, &pgErr):
		switch pgErr.Code {
		case "28P01":
			return "invalid password (SQLSTATE 28P01)"
		case "28000":
			return "authorization rejected (SQLSTATE 28000), check pg_hba.conf"
		case "3D000":
			return "database does not exist (SQLSTATE 3D000)"
		case "53300":
			return "too many connections (SQLSTATE 53300)"
		default:
			return "PostgreSQL rejected connection"
		}
	case errors.As(err, &hostnameErr):
		return "TLS certificate hostname mismatch"
	case errors.As(err, &certErr):
		return "TLS certificate verification failed"
	case errors.As(err, &dnsErr):
		return "hostname lookup failed"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection refused"
	case errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH):
		return "network or host unreachable"
	case errors.Is(err, context.Canceled):
		return "connection canceled"
	case errors.Is(err, context.DeadlineExceeded), pgconn.Timeout(err):
		return "connection timed out"
	// pgconn does not expose a typed error for this negotiation failure.
	case strings.Contains(err.Error(), "server refused TLS connection"):
		return "server refused TLS connection"
	default:
		return "unknown connection error"
	}
}
