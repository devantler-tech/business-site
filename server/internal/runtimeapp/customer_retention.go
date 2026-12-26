package runtimeapp

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/devantler-tech/business-site/server/internal/identity"
	"github.com/devantler-tech/business-site/server/internal/zitadel"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrCustomerRetention is the only diagnostic from the check.
var ErrCustomerRetention = errors.New("customer retention check incomplete")

const retentionProjection = "/run/customer-retention/"

// CheckCustomerRetention reads a confined subset of the existing portal settings.
// No inherited portal settings, guard signing key, provisioning or removal writer,
// payment settings, serving endpoints or background workers are needed.
func CheckCustomerRetention(ctx context.Context, filename string) (identity.CustomerRetention, error) {
	var empty identity.CustomerRetention
	if filename != retentionProjection+"settings" || os.Geteuid() <= 0 || os.Getegid() <= 0 || ctx.Err() != nil {
		return empty, ErrCustomerRetention
	}
	data, err := projectionBytes(filename)
	if err != nil {
		return empty, ErrCustomerRetention
	}
	settings, err := parsePortalSettings(data)
	if err != nil || !retentionSettings(settings) {
		return empty, ErrCustomerRetention
	}
	directory, err := readCustomerDirectoryConfig(func(key string) string { return settings[key] })
	if err != nil {
		return empty, ErrCustomerRetention
	}
	token, err := projectionBytes(directory.tokenFile)
	if err != nil {
		return empty, ErrCustomerRetention
	}
	reader, err := zitadel.New(directory.url, directory.org, func() (string, error) { return trimInputLineEnding(string(token)), nil }, customerProviderHTTPClient(nil))
	if err != nil {
		return empty, ErrCustomerRetention
	}

	// Reuse the confined TLS parser and pool bounds. The check verifies
	// the actual reader in its snapshot before making any directory request.
	cfg, err := migrationConfig(settings["PORTAL_DATABASE_URL"])
	if err != nil {
		return empty, ErrCustomerRetention
	}
	return checkRetentionStore(ctx, cfg, settings, reader)
}

func checkRetentionStore(ctx context.Context, cfg *pgxpool.Config, settings map[string]string, reader identity.CustomerRetentionReader) (identity.CustomerRetention, error) {
	var empty identity.CustomerRetention
	cfg.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	cfg.ConnConfig.RuntimeParams["row_security"] = "off"
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	pool, err := newPortalStore(ctx, cfg)
	if err != nil {
		return empty, ErrCustomerRetention
	}
	defer pool.Close()
	summary, err := identity.CheckCustomerRetention(ctx, pool, settings["PORTAL_OIDC_ISSUER"], strings.Split(settings["PORTAL_OPERATOR_SUBJECTS"], ","), reader, settings["PORTAL_RETENTION_CONTROL_ID"])
	if err != nil || ctx.Err() != nil {
		return empty, ErrCustomerRetention
	}
	return summary, nil
}

func retentionSettings(settings map[string]string) bool {
	required := [...]string{"PORTAL_DATABASE_URL", "PORTAL_OIDC_ISSUER", "PORTAL_OPERATOR_SUBJECTS", "PORTAL_ZITADEL_URL", "PORTAL_ZITADEL_ORG_ID", "PORTAL_ZITADEL_TOKEN_PROJECTION_FILE", "PORTAL_RETENTION_CONTROL_ID"}
	for _, key := range required {
		if settings[key] == "" {
			return false
		}
	}
	// Bind paths before opening either file. migrationConfig separately
	// enforces a single TLS target and rejects repeated or unknown options.
	db, err := url.Parse(settings["PORTAL_DATABASE_URL"])
	return err == nil && len(settings) == len(required) && settings["PORTAL_OIDC_ISSUER"] == customeridentity.PortalIssuer &&
		settings["PORTAL_ZITADEL_TOKEN_PROJECTION_FILE"] == retentionProjection+"reader-token" &&
		db.Query().Get("sslrootcert") == retentionProjection+"ca.crt"
}
