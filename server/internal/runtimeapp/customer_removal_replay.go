package runtimeapp

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/identity"
	"github.com/jackc/pgx/v5/pgxpool"
)

const restoreControlProjection = "/run/customer-restore-control"

type customerRemovalReplayProjection struct {
	Hold          customerRestoreBinding `json:"hold"`
	Issuer        string                 `json:"issuer"`
	Organization  string                 `json:"organization"`
	Operators     []string               `json:"operators"`
	DatabaseFile  string                 `json:"databaseProjection"`
	ProviderCA    string                 `json:"providerCAProjection"`
	GuardFile     string                 `json:"guardProjection"`
	WriterFile    string                 `json:"writerProjection"`
	JournalFile   string                 `json:"journalProjection"`
	JournalSHA256 string                 `json:"journalScopeSha256"`
}

// ReplayRestoredCustomerRemovals runs only with a live hold over the original
// restore resources. It uses the mounted recovery reader and never serves HTTP.
func ReplayRestoredCustomerRemovals(ctx context.Context, filename string) (string, error) {
	var input customerRemovalReplayProjection
	if !readPrivateJSONProjection(filename, &input) || !input.Hold.valid() || !customerRestoreSHA.MatchString(input.JournalSHA256) {
		return "", ErrConfig
	}
	paths := map[string]bool{filename: true}
	for _, path := range []string{input.DatabaseFile, input.ProviderCA, input.GuardFile, input.WriterFile, input.JournalFile} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || paths[path] || strings.HasPrefix(path, restoreControlProjection+"/") {
			return "", ErrConfig
		}
		paths[path] = true
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Minute)
	defer cancel()
	hold, err := projectedCustomerRestoreHold(input.Hold)
	if err != nil || !hold.active(ctx) {
		return "", ErrConfig
	}
	held := func() bool { return hold.active(ctx) }
	client, err := projectedCustomerRestoreProvider(input.ProviderCA)
	if err != nil {
		return "", err
	}
	defer client.CloseIdleConnections()
	connection, err := migrationProjectedConnection(input.DatabaseFile)
	ns := input.Hold.namespace()
	if err != nil || !validCustomerRestoreDatabase(connection, ns) {
		return "", ErrConfig
	}
	settings, err := pgxpool.ParseConfig(connection)
	if err != nil || len(settings.ConnConfig.Fallbacks) != 0 || settings.ConnConfig.TLSConfig == nil || settings.ConnConfig.TLSConfig.InsecureSkipVerify {
		return "", ErrConfig
	}
	pool, err := connectPortalStore(ctx, settings, portalStoreCommand)
	if err != nil {
		return "", ErrConfig
	}
	defer pool.Close()
	directory := customerDirectoryConfig{
		url: "https://accounts-restore." + ns + ".svc.cluster.local", org: input.Organization,
	}
	provider, err := readCustomerRemovalWriter(directory, customerRemovalConfig{guard: input.GuardFile, writer: input.WriterFile}, client)
	if err != nil {
		return "", ErrConfig
	}
	store, err := readCustomerRemovalJournal(input.JournalFile, input.JournalSHA256, ns)
	if err != nil {
		return "", ErrConfig
	}
	replay, err := identity.NewRestoredCustomerRemoval(pool, input.Issuer, input.Operators, provider, held)
	project := func(ctx context.Context, removal identity.ProjectRemoval) error {
		return identity.ReplayProjectRemoval(ctx, pool, input.Issuer, input.Operators, removal, held)
	}
	if err != nil || store.ReplayRemovals(ctx, input.Issuer, input.Organization, held, replay, project) != nil {
		return "", ErrConfig
	}
	// Bind the successful result to the protected run and the journal scope.
	proof, err := json.Marshal(input.Hold)
	if err != nil || ctx.Err() != nil {
		return "", ErrConfig
	}
	digest := sha256.Sum256(append(proof, input.JournalSHA256...))
	return hex.EncodeToString(digest[:]), nil
}

// Trust the restore authority only for the private provider. The journal and
// Kubernetes readers keep their own transport trust.
func projectedCustomerRestoreProvider(filename string) (*http.Client, error) {
	ca, err := projectionBytes(filename)
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(ca) {
		return nil, ErrConfig
	}
	return customerProviderHTTPClient(roots), nil
}

func validCustomerRestoreDatabase(connection, namespace string) bool {
	u, err := url.Parse(connection)
	if err != nil || u.Scheme != "postgres" || u.User == nil || u.Path != "/portal" || u.Fragment != "" ||
		u.Host != customerRestorePortalDB+"-rw."+namespace+".svc.cluster.local:5432" {
		return false
	}
	password, set := u.User.Password()
	args, err := url.ParseQuery(u.RawQuery)
	return err == nil && u.User.Username() == "portal_runtime" && set && password != "" && len(args) == 2 &&
		len(args["sslmode"]) == 1 && args.Get("sslmode") == "verify-full" &&
		len(args["sslrootcert"]) == 1 && filepath.IsAbs(args.Get("sslrootcert"))
}

func projectedCustomerRestoreHold(binding customerRestoreBinding) (customerRestoreHold, error) {
	namespace, namespaceErr := projectionBytes(restoreControlProjection + "/namespace")
	token, tokenErr := projectionBytes(restoreControlProjection + "/token")
	ca, caErr := projectionBytes(restoreControlProjection + "/ca.crt")
	api := net.ParseIP(os.Getenv("KUBERNETES_SERVICE_HOST"))
	roots := x509.NewCertPool()
	bearer := strings.TrimSpace(string(token))
	if namespaceErr != nil || tokenErr != nil || caErr != nil || api == nil ||
		strings.TrimSpace(string(namespace)) != binding.namespace() || !validRemovalCredential(bearer) || !roots.AppendCertsFromPEM(ca) {
		return customerRestoreHold{}, ErrConfig
	}
	client := &http.Client{
		Timeout: 4 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return customerRestoreHold{binding: binding, base: "https://" + net.JoinHostPort(api.String(), "443"), token: bearer, client: client}, nil
}
