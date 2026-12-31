package runtimeapp

import (
	"context"
	"log/slog"
	"net"
	"net/mail"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/devantler-tech/business-site/server/internal/identity"
	pmail "github.com/devantler-tech/business-site/server/internal/mail"
)

// mailConfig configures one optional transport for the portal's own emails.
type mailConfig struct {
	usernameFile, passwordFile, addr, from, reviewAddressFile string
	operator                                                  string // where the operator is told about customers' actions
	sesRegion, sesRoleARN, sesTokenFile                       string
}

var (
	sesRegionPattern = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[1-9][0-9]*$`)
	sesRolePattern   = regexp.MustCompile(`^arn:aws:iam::[0-9]{12}:role/[a-zA-Z0-9_+=,.@/-]+$`)
)

// readMailConfig requires a complete configuration for exactly one transport
// whenever mail settings are provided.
func readMailConfig(getenv func(string) string) (mailConfig, error) {
	c := mailConfig{
		usernameFile:      getenv("PORTAL_SMTP_USERNAME_FILE"),
		passwordFile:      getenv("PORTAL_SMTP_PASSWORD_FILE"),
		addr:              getenv("PORTAL_SMTP_ADDR"),
		from:              getenv("PORTAL_MAIL_FROM"),
		operator:          getenv("PORTAL_OPERATOR_MAIL"),
		reviewAddressFile: getenv("PORTAL_TRUSTPILOT_AFS_ADDRESS_FILE"),
		sesRegion:         getenv("PORTAL_SES_REGION"),
		sesRoleARN:        getenv("PORTAL_SES_ROLE_ARN"),
		sesTokenFile:      getenv("PORTAL_SES_TOKEN_FILE"),
	}
	if c == (mailConfig{}) {
		return c, nil
	}
	if c.reviewAddressFile != "" && !filepath.IsAbs(c.reviewAddressFile) {
		return mailConfig{}, ErrConfig
	}
	if c.from == "" {
		c.from = pmail.DefaultFrom
	}
	if !plainAddress(c.from) || c.operator != "" && !plainAddress(c.operator) {
		return mailConfig{}, ErrConfig
	}
	if c.sesRegion != "" || c.sesRoleARN != "" || c.sesTokenFile != "" {
		if c.addr != "" || c.usernameFile != "" || c.passwordFile != "" || !filepath.IsAbs(c.sesTokenFile) ||
			!sesRegionPattern.MatchString(c.sesRegion) || !sesRolePattern.MatchString(c.sesRoleARN) {
			return mailConfig{}, ErrConfig
		}
		return c, nil
	}
	if c.addr == "" {
		c.addr = pmail.DefaultAddr
	}
	host, port, err := net.SplitHostPort(c.addr)
	if err != nil || host == "" || port != "587" || !filepath.IsAbs(c.usernameFile) || !filepath.IsAbs(c.passwordFile) {
		return mailConfig{}, ErrConfig
	}
	return c, nil
}

// plainAddress accepts an email address without a name.
func plainAddress(address string) bool {
	parsed, err := mail.ParseAddress(address)
	return err == nil && parsed.Name == "" && parsed.Address == address
}

type sesIdentityFile string

func (f sesIdentityFile) GetIdentityToken() ([]byte, error) {
	return projectionBytes(string(f))
}

func (c mailConfig) newSender() (*pmail.Sender, error) {
	if c.sesTokenFile != "" {
		token := sesIdentityFile(c.sesTokenFile)
		if _, err := token.GetIdentityToken(); err != nil {
			return nil, ErrConfig
		}
		return pmail.NewSES(c.sesRegion, c.sesRoleARN, c.from, token)
	}
	var values [2]string
	for i, file := range []string{c.usernameFile, c.passwordFile} {
		data, err := projectionBytes(file)
		if err != nil {
			return nil, ErrConfig
		}
		values[i] = trimInputLineEnding(string(data))
	}
	return pmail.New(c.addr, values[0], values[1], c.from, nil)
}

// startMail opens the configured sender and starts the queued email workers.
// The returned function stops the workers.
func startMail(f *identity.Foundation, c mailConfig) (func(), error) {
	if c == (mailConfig{}) {
		return func() {}, nil
	}
	if os.Geteuid() <= 0 || os.Getegid() <= 0 {
		return nil, ErrConfig
	}
	sender, err := c.newSender()
	if err != nil {
		return nil, ErrConfig
	}
	var reviewAddress string
	if c.reviewAddressFile != "" {
		data, err := projectionBytes(c.reviewAddressFile)
		address := trimInputLineEnding(string(data))
		if err == nil && pmail.ValidReviewInvitationAddress(address) {
			reviewAddress = address
		} else {
			slog.Warn("portal: review invitation delivery is unavailable")
		}
	}
	if err = f.EnableMail(sender); err != nil {
		return nil, ErrConfig
	}
	if c.operator != "" {
		if err = f.EnableOperatorMail(c.operator); err != nil {
			return nil, ErrConfig
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	var workers sync.WaitGroup
	workers.Go(func() { f.RunMail(ctx, time.Minute) })
	workers.Go(func() { f.RunHostedDomainChecks(ctx) })
	if c.operator != "" {
		workers.Go(func() { f.RunHostedWebsiteChecks(ctx) })
	}
	if reviewAddress != "" {
		workers.Go(func() { f.RunReviewInvitations(ctx, time.Minute, reviewAddress, sender.SendReviewInvitation) })
	}
	return func() { cancel(); workers.Wait() }, nil
}
