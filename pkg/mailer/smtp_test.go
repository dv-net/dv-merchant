package mailer

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"

	"github.com/emersion/go-smtp"
)

const rejectedRcpt = "rejected@example.com"

type testBackend struct{}

func (testBackend) NewSession(*smtp.Conn) (smtp.Session, error) { return &testSession{}, nil }

type testSession struct{}

func (*testSession) Reset()                               {}
func (*testSession) Logout() error                        { return nil }
func (*testSession) Mail(string, *smtp.MailOptions) error { return nil }
func (*testSession) Data(r io.Reader) error               { _, err := io.Copy(io.Discard, r); return err }

func (*testSession) Rcpt(to string, _ *smtp.RcptOptions) error {
	if to == rejectedRcpt {
		return &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 1, 1}, Message: "mailbox unavailable"}
	}
	return nil
}

func startTestServer(t *testing.T) string {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := smtp.NewServer(testBackend{})
	srv.Domain = "localhost"
	srv.AllowInsecureAuth = true
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	return l.Addr().String()
}

// Failed sends must release their pool slot; otherwise after MaxConn failures
// every Send returns ErrNoAvailableConnections until restart.
func TestSMTPPoolFailedSendsDoNotExhaustPool(t *testing.T) {
	addr := startTestServer(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pool, err := NewSMTPPool(ctx, &PoolOptions{Address: addr, MaxConn: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	for i := 0; i < 10; i++ {
		err := pool.Send("from@example.com", []string{rejectedRcpt}, strings.NewReader("Subject: x\r\n\r\nbody\r\n"))
		if err == nil {
			t.Fatalf("attempt %d: expected rcpt rejection", i)
		}
		if errors.Is(err, ErrNoAvailableConnections) {
			t.Fatalf("attempt %d: pool exhausted by failed sends", i)
		}
	}

	if err := pool.Send("from@example.com", []string{"ok@example.com"}, strings.NewReader("Subject: x\r\n\r\nbody\r\n")); err != nil {
		t.Fatalf("send after failures: %v", err)
	}
	if got := pool.activeConn.Load(); got != 0 {
		t.Fatalf("activeConn = %d, want 0", got)
	}
}
