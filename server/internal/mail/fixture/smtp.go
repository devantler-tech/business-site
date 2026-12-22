// Package fixture provides a loopback SMTP receiver for tests.
package fixture

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"io"
	"math/big"
	"mime"
	"mime/multipart"
	"net"
	"net/mail"
	"strings"
	"sync"
	"testing"
	"time"
)

// Username and Password are the fictional SMTP credentials accepted by the receiver.
const (
	Username = "user"
	Password = "secret"
)

// Message captures the SMTP envelope and the original DATA body.
type Message struct {
	From, To, Data string
}

// Server is a loopback receiver with a certificate trusted only by the fixture.
type Server struct {
	Addr  string
	Roots *x509.CertPool

	offerTLS  bool
	dataReply string
	mu        sync.Mutex
	auth      bool
	messages  []Message
}

// Start runs a receiver until the test ends. An empty reply closes the
// connection after DATA without confirming delivery.
func Start(t *testing.T, offerTLS bool, dataReply string) *Server {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"}, DNSNames: []string{"localhost"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Error("close loopback SMTP receiver", err)
		}
	})
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{Addr: net.JoinHostPort("localhost", port), Roots: roots, offerTLS: offerTLS, dataReply: dataReply}
	config := &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
	}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go server.serve(conn, config)
		}
	}()
	return server
}

// Messages returns a snapshot of all complete messages written to DATA.
func (s *Server) Messages() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Message(nil), s.messages...)
}

// AuthenticationAttempted reports whether the sender issued an AUTH command.
func (s *Server) AuthenticationAttempted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.auth
}

func (s *Server) serve(conn net.Conn, config *tls.Config) {
	defer func() { _ = conn.Close() }() // Always close even when the peer has gone away.
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return
	}
	r, w := bufio.NewReader(conn), bufio.NewWriter(conn)
	reply := func(line string) { _, _ = w.WriteString(line + "\r\n"); _ = w.Flush() }
	reply("220 localhost fixture")
	var msg Message
	secure, authenticated := false, false
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		verb, _, _ := strings.Cut(line, " ")
		switch {
		case verb == "EHLO" && s.offerTLS && !secure:
			reply("250-localhost\r\n250 STARTTLS")
		case verb == "EHLO":
			reply("250-localhost\r\n250 AUTH PLAIN")
		case verb == "STARTTLS" && s.offerTLS && !secure:
			reply("220 go ahead")
			conn = tls.Server(conn, config)
			r, w = bufio.NewReader(conn), bufio.NewWriter(conn)
			secure = true
		case verb == "AUTH":
			s.mu.Lock()
			s.auth = true
			s.mu.Unlock()
			decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(line, "AUTH PLAIN "))
			authenticated = secure && err == nil && string(decoded) == "\x00"+Username+"\x00"+Password
			if !authenticated {
				reply("535 authentication failed")
				continue
			}
			reply("235 ok")
		case verb == "MAIL" && authenticated:
			msg.From = line
			reply("250 ok")
		case verb == "RCPT" && authenticated:
			msg.To = line
			reply("250 ok")
		case verb == "DATA" && authenticated && msg.From != "" && msg.To != "":
			reply("354 go ahead")
			data, err := readData(r)
			if err != nil {
				return
			}
			msg.Data = data
			s.mu.Lock()
			s.messages = append(s.messages, msg)
			s.mu.Unlock()
			if s.dataReply == "" {
				return
			}
			reply(s.dataReply)
			msg = Message{}
		case verb == "QUIT":
			reply("221 bye")
			return
		default:
			reply("502 unknown")
		}
	}
}

func readData(r *bufio.Reader) (string, error) {
	var data strings.Builder
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return "", err
		}
		if line == ".\r\n" {
			return data.String(), nil
		}
		if strings.HasPrefix(line, "..") {
			line = line[1:]
		}
		data.WriteString(line)
	}
}

// Bodies returns the plain text and the HTML of a multipart message, with LF
// line endings, and the content types of every part in order.
func (m Message) Bodies() (text, html string, types []string, err error) {
	message, err := mail.ReadMessage(strings.NewReader(m.Data))
	if err != nil {
		return "", "", nil, err
	}
	err = walk(message.Header.Get("Content-Type"), message.Body, func(mediaType, body string) {
		types = append(types, mediaType)
		switch mediaType {
		case "text/plain":
			text += strings.ReplaceAll(body, "\r\n", "\n")
		case "text/html":
			html += strings.ReplaceAll(body, "\r\n", "\n")
		}
	})
	return text, html, types, err
}

func walk(contentType string, body io.Reader, visit func(mediaType, body string)) error {
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(mediaType, "multipart/") {
		data, err := io.ReadAll(body)
		visit(mediaType, string(data))
		return err
	}
	visit(mediaType, "")
	parts := multipart.NewReader(body, params["boundary"])
	for {
		// NextPart decodes quoted-printable parts.
		part, err := parts.NextPart()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err = walk(part.Header.Get("Content-Type"), part, visit); err != nil {
			return err
		}
	}
}
