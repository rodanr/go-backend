package smtp_test

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"example.com/go-backend/internal/integrations/smtp"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/mail"
)

// server is a minimal in-process SMTP server: enough of the protocol to
// observe exactly what the client sends. It never offers STARTTLS.
type server struct {
	ln    net.Listener
	mu    sync.Mutex
	conns int
	cmds  []string
	data  string
	mute  bool // accept connections but never speak (to test timeouts)

	rejectRcpt bool // refuse every recipient, naming it in the reply as real servers do
	dropOnQuit bool // hang up instead of answering QUIT
	done       chan struct{}
}

func newServer(t *testing.T, mute bool) *server {
	t.Helper()
	return newServerWith(t, func(s *server) { s.mute = mute })
}

func newServerWith(t *testing.T, configure func(*server)) *server {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &server{ln: ln, done: make(chan struct{})}
	configure(s)
	t.Cleanup(func() { close(s.done); _ = ln.Close() })
	go s.serve()
	return s
}

func (s *server) addr() string { return s.ln.Addr().String() }

func (s *server) serve() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.conns++
		s.mu.Unlock()
		go s.handle(c)
	}
}

func (s *server) handle(c net.Conn) {
	defer func() { _ = c.Close() }()
	if s.mute {
		<-s.done // hold the connection open and silent until the test ends
		return
	}
	r := bufio.NewReader(c)
	write := func(line string) { _, _ = c.Write([]byte(line + "\r\n")) }
	write("220 test ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		s.mu.Lock()
		s.cmds = append(s.cmds, line)
		s.mu.Unlock()
		switch verb := strings.ToUpper(strings.Fields(line + " x")[0]); verb {
		case "EHLO", "HELO":
			write("250-test")
			write("250 8BITMIME")
		case "MAIL":
			write("250 ok")
		case "RCPT":
			if s.rejectRcpt {
				write("550 5.1.1 <" + strings.Trim(strings.TrimPrefix(strings.ToUpper(line), "RCPT TO:"), "<>") + "> user unknown")
				continue
			}
			write("250 ok")
		case "DATA":
			write("354 go ahead")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			s.mu.Lock()
			s.data = b.String()
			s.mu.Unlock()
			write("250 queued")
		case "QUIT":
			if !s.dropOnQuit {
				write("221 bye")
			}
			return
		default:
			write("502 not implemented")
		}
	}
}

func (s *server) snapshot() (conns int, cmds []string, data string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conns, append([]string(nil), s.cmds...), s.data
}

var now = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

func sender(addr string, mod func(*smtp.Config)) *smtp.Sender {
	cfg := smtp.Config{Addr: addr, From: "noreply@example.com", Timeout: 2 * time.Second}
	if mod != nil {
		mod(&cfg)
	}
	return smtp.New(cfg, clock.Fixed(now))
}

func TestSendDeliversAWellFormedMessage(t *testing.T) {
	t.Parallel()
	srv := newServer(t, false)

	err := sender(srv.addr(), nil).Send(context.Background(), mail.Message{
		To: "ann@example.com", Subject: "Confirm your email — ünïcode", Text: "Your code: et_abc\r\n.a line that starts with a dot\r\nbye",
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}

	_, cmds, data := srv.snapshot()
	joined := strings.Join(cmds, "\n")
	if !strings.Contains(joined, "MAIL FROM:<noreply@example.com>") || !strings.Contains(joined, "RCPT TO:<ann@example.com>") {
		t.Fatalf("envelope = %q", joined)
	}
	for _, want := range []string{
		"From: noreply@example.com\r\n", "To: ann@example.com\r\n", "MIME-Version: 1.0\r\n",
		"Content-Type: text/plain; charset=UTF-8\r\n", "Content-Transfer-Encoding: quoted-printable\r\n",
		"Date: Wed, 18 Nov 2026 10:00:00 +0000\r\n", "Message-ID: <",
	} {
		if !strings.Contains(data, want) {
			t.Errorf("message lacks %q:\n%s", want, data)
		}
	}
	if !strings.Contains(data, "Subject: =?utf-8?q?") {
		t.Errorf("a non-ASCII subject must be MIME-encoded:\n%s", data)
	}
	if !strings.Contains(data, "Your code: et_abc") {
		t.Errorf("body missing:\n%s", data)
	}
}

func TestInjectionAttemptsNeverReachTheNetwork(t *testing.T) {
	t.Parallel()
	srv := newServer(t, false)

	for name, m := range map[string]mail.Message{
		"subject":   {To: "a@example.com", Subject: "Hi\r\nBcc: evil@example.com", Text: "x"},
		"recipient": {To: "a@example.com\r\nRCPT TO:<evil@example.com>", Subject: "Hi", Text: "x"},
	} {
		if err := sender(srv.addr(), nil).Send(context.Background(), m); !errors.Is(err, mail.ErrInvalidMessage) {
			t.Errorf("%s: err = %v, want ErrInvalidMessage", name, err)
		}
	}
	if conns, _, _ := srv.snapshot(); conns != 0 {
		t.Fatalf("%d connections opened: an invalid message must be rejected before dialing", conns)
	}
}

func TestRequireTLSRefusesAnUnencryptedServer(t *testing.T) {
	t.Parallel()
	srv := newServer(t, false)

	err := sender(srv.addr(), func(c *smtp.Config) { c.RequireTLS = true }).Send(context.Background(),
		mail.Message{To: "a@example.com", Subject: "Hi", Text: "x"})

	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("err = %v", err)
	}
	if _, cmds, _ := srv.snapshot(); strings.Contains(strings.Join(cmds, "\n"), "MAIL FROM") {
		t.Fatal("no message may be sent over an unencrypted connection when TLS is required")
	}
}

func TestCredentialsAreNeverSentInTheClear(t *testing.T) {
	t.Parallel()
	srv := newServer(t, false)

	err := sender(srv.addr(), func(c *smtp.Config) { c.Username, c.Password = "user", "hunter2-secret" }).Send(context.Background(),
		mail.Message{To: "a@example.com", Subject: "Hi", Text: "x"})

	if err == nil || !strings.Contains(err.Error(), "credentials") {
		t.Fatalf("err = %v", err)
	}
	_, cmds, data := srv.snapshot()
	if all := strings.Join(cmds, "\n") + data; strings.Contains(all, "AUTH") || strings.Contains(all, "hunter2") {
		t.Fatalf("the password reached the wire: %q", all)
	}
}

func TestAStalledServerCannotPinAWorker(t *testing.T) {
	t.Parallel()
	srv := newServer(t, true)

	start := time.Now()
	err := sender(srv.addr(), func(c *smtp.Config) { c.Timeout = 300 * time.Millisecond }).Send(context.Background(),
		mail.Message{To: "a@example.com", Subject: "Hi", Text: "x"})

	if err == nil {
		t.Fatal("expected a timeout error")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Send took %s; the timeout must bound the whole conversation", elapsed)
	}
}

func TestFakeRecordsAndCanFail(t *testing.T) {
	t.Parallel()
	f := &smtp.Fake{}
	if err := f.Send(context.Background(), mail.Message{To: "a@example.com", Subject: "s", Text: "t"}); err != nil {
		t.Fatal(err)
	}
	f.Err = errors.New("provider down")
	if err := f.Send(context.Background(), mail.Message{}); err == nil {
		t.Fatal("expected the configured failure")
	}
	if len(f.Sent()) != 1 {
		t.Fatalf("sent = %v", f.Sent())
	}
}

// The server has accepted the message when QUIT fails; reporting an error then
// would make the job retry and send the same email twice.
func TestAFailingQuitAfterAnAcceptedMessageIsNotAnError(t *testing.T) {
	t.Parallel()
	srv := newServerWith(t, func(s *server) { s.dropOnQuit = true })

	err := sender(srv.addr(), nil).Send(context.Background(), mail.Message{To: "a@example.com", Subject: "Hi", Text: "x"})
	if err != nil {
		t.Fatalf("err = %v: the message was accepted", err)
	}
}

// Logs and job error records must not collect recipient addresses from the
// provider's replies.
func TestRejectedRecipientsDoNotLeakIntoTheError(t *testing.T) {
	t.Parallel()
	srv := newServerWith(t, func(s *server) { s.rejectRcpt = true })

	err := sender(srv.addr(), nil).Send(context.Background(), mail.Message{To: "private.person@example.com", Subject: "Hi", Text: "x"})

	if err == nil || strings.Contains(strings.ToLower(err.Error()), "private.person") {
		t.Fatalf("err = %v: want a failure without the address", err)
	}
}

func TestASenderThatIsNotAPlainAddressIsRefusedBeforeDialing(t *testing.T) {
	t.Parallel()
	srv := newServer(t, false)

	for _, from := range []string{"App <noreply@example.com>", "noreply@example.com\r\nBcc: x@y.z", ""} {
		err := sender(srv.addr(), func(c *smtp.Config) { c.From = from }).Send(context.Background(), mail.Message{To: "a@example.com", Subject: "Hi", Text: "x"})
		if err == nil {
			t.Errorf("From %q accepted", from)
		}
	}
	if conns, _, _ := srv.snapshot(); conns != 0 {
		t.Fatalf("%d connections opened for an invalid sender", conns)
	}
}
