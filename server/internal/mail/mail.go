// Package mail sends the portal's emails from one fixed address via SES or
// authenticated SMTP with required STARTTLS. Errors omit message content and
// addresses.
package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"
)

// DefaultAddr is the SES SMTP endpoint of the site's sender.
const DefaultAddr = "email-smtp.eu-central-1.amazonaws.com:587"

// DefaultFrom is the only address the sender may use.
const DefaultFrom = "no-reply@devantler.tech"

// replyTo is where a customer's reply goes. The emails name the same address in their text.
const replyTo = "ned@devantler.tech"

// ErrDeliveryUnconfirmed means the server may have accepted the message.
// Callers that need to avoid duplicates should reconcile before resending.
var ErrDeliveryUnconfirmed = errors.New("mail: delivery unconfirmed")

// Failure is an email that was certainly not accepted. Its fixed words name the
// step that failed and nothing about the message.
type Failure string

func (f Failure) Error() string { return "mail: " + string(f) }

// Sender submits messages from a fixed address using the configured transport.
type Sender struct {
	addr, host, username, password string
	from                           mail.Address
	roots                          *x509.CertPool // nil: the system roots
	ses                            *sesSender
}

// New returns a sender. roots is nil outside tests.
func New(addr, username, password, from string, roots *x509.CertPool) (*Sender, error) {
	host, port, err := net.SplitHostPort(addr)
	sender, fromErr := mail.ParseAddress(from)
	if err != nil || host == "" || port == "" || username == "" || password == "" || fromErr != nil || sender.Name != "" {
		return nil, errors.New("mail: invalid sender configuration")
	}
	return &Sender{addr: addr, host: host, username: username, password: password, from: mail.Address{Name: "Devantler Tech", Address: sender.Address}, roots: roots}, nil
}

// Message is one email, written as plain text. ID makes its Message-ID unique.
// Send adds the designed HTML view of the same text.
type Message struct {
	ID, To, Subject, Body string
	Attachment            *Attachment
}

// Attachment is one file sent with a message. Name is a fixed ASCII file name.
type Attachment struct {
	Name, ContentType string
	Data              []byte
}

// Send submits one message and returns nil when the server confirms acceptance.
// ErrDeliveryUnconfirmed means the provider's reply did not settle the outcome.
func (s *Sender) Send(ctx context.Context, m Message) error {
	return s.submit(ctx, m, withAttachment(m.Attachment, brandedPart(m)))
}

func (s *Sender) submit(ctx context.Context, m Message, content []byte) error {
	to, err := DeliveryAddress(m.To)
	if errors.Is(err, ErrAddressLetters) {
		return err
	}
	if err != nil || m.ID == "" || strings.ContainsAny(m.ID+m.Subject, "\r\n<>") || m.Subject == "" || m.Body == "" {
		return Failure("invalid message")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if s.ses != nil {
		return s.ses.send(ctx, s.from.String(), to, s.format(to, m, content))
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", s.addr)
	if err != nil {
		return Failure("server unreachable")
	}
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	c, err := smtp.NewClient(conn, s.host)
	if err != nil {
		_ = conn.Close()
		return Failure("server refused the session")
	}
	defer func() { _ = c.Close() }()
	if err = c.Hello("devantler.tech"); err != nil {
		return Failure("server refused the greeting")
	}
	if ok, _ := c.Extension("STARTTLS"); !ok {
		return Failure("server offers no STARTTLS")
	}
	if err = c.StartTLS(&tls.Config{ServerName: s.host, MinVersion: tls.VersionTLS12, RootCAs: s.roots}); err != nil {
		return Failure("TLS failed")
	}
	if err = c.Auth(smtp.PlainAuth("", s.username, s.password, s.host)); err != nil {
		return Failure("authentication refused")
	}
	if err = c.Mail(s.from.Address); err != nil {
		return Failure("sender refused")
	}
	if err = c.Rcpt(to); err != nil {
		return Failure("recipient refused")
	}
	w, err := c.Data()
	if err != nil {
		return Failure("message refused")
	}
	if _, err = w.Write(s.format(to, m, content)); err != nil {
		return Failure("message not sent")
	}
	if err = w.Close(); err != nil {
		// Finishing DATA sends the terminator before reading the server's reply.
		var reply *textproto.Error
		if errors.As(err, &reply) && reply.Code >= 400 && reply.Code < 600 {
			return Failure("message refused")
		}
		return ErrDeliveryUnconfirmed
	}
	_ = c.Quit()
	return nil
}

// format renders the headers before the message content, which starts with its own.
func (s *Sender) format(to string, m Message, content []byte) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "From: %s\r\nReply-To: <%s>\r\nTo: <%s>\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s@devantler.tech>\r\nMIME-Version: 1.0\r\n",
		s.from.String(), replyTo, to, mime.QEncoding.Encode("UTF-8", m.Subject), time.Now().UTC().Format(time.RFC1123Z), m.ID)
	b.Write(content)
	return b.Bytes()
}
