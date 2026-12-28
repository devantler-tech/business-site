// business-site serves a validated public artifact and the default-off portal.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/devantler-tech/business-site/server/internal/runtimeapp"
	"github.com/devantler-tech/business-site/server/internal/webapp"
	"github.com/open-feature/go-sdk/openfeature/isolated"
)

// The source-owned packager sets these together from the checked-out source and
// actual audited bytes. An ordinary go build is not a distributable package.
var revision, publicDigest, buildMode string

// publicProfile is a permanent package variant, not a portal activation gate.
var publicProfile = "default"

// loadPublic confines artifact reads to the configured root and snapshots bytes.
func loadPublic(directory string) (*webapp.Artifact, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, webapp.ErrArtifact
	}
	defer func() {
		// The snapshot owns copied bytes, not this read-only directory handle.
		// Closing that handle is best-effort cleanup after the load verdict.
		_ = root.Close()
	}()
	return webapp.Load(root.FS())
}

// stopWait is how long the site keeps answering after the stop signal, while the gateway still sends
// visits to it. With the ten seconds for open requests it stays inside the pod's thirty seconds.
const stopWait = 5 * time.Second

// runCommand validates package identity and private dependencies before opening a listener. The site itself
// runs until serving ends, and every other command until ctx does.
// It keeps listener creation injectable without releasing a test port.
// The ordinary command always uses net.Listen; validation and ownership are shared.
func runCommand(ctx, serving context.Context, args []string, output io.Writer, listenTCP func(string, string) (net.Listener, error)) error {
	options := flag.NewFlagSet("business-site", flag.ContinueOnError)
	options.SetOutput(io.Discard)
	public := options.String("public", "./public", "packaged public artifact directory")
	listen := options.String("listen", "127.0.0.1:8080", "HTTP listener behind an eventual trusted TLS gateway")
	check := options.Bool("check-public", false, "validate public bytes and print their digest without starting services")
	version := options.Bool("version", false, "print package identity without starting services")
	releaseVersion := options.String("release-version", "", "stable deployment version shown in the footer")
	disclosure := options.String("company-disclosure-file", "", "private projected two-line company disclosure")
	projection := options.String("company-disclosure-projection", "", "explicit confined company projection for the non-root application group")
	checkServing := options.Bool("check-serving-public", false, "validate the served profile and print its sanitized receipt")
	migrate := options.Bool("migrate", false, "run one bounded schema migration job without serving HTTP")
	migrationFile := options.String("migration-database-file", "", "private verified-TLS migration connection file")
	migrationProjection := options.String("migration-database-projection", "", "migration connection file in a Kubernetes Secret projection for the non-root job group")
	retention := options.Bool("retention-purge", false, "delete former clients' portal records and closed content reports after their retention periods, without serving HTTP")
	weekly := options.Bool(weeklyNumbersOption, false, "report the last two weeks as business totals, without serving HTTP")
	oldEnquiry := options.Bool(oldEnquiriesOption, false, "count old enquiries in the business mailbox, without serving HTTP")
	mailbox := options.String(mailboxOption, "", "read-only mailbox sign-in for --old-enquiries from a confined projection")
	retentionCheck := options.String(retentionCheckOption, "", "check customer sign-in deadlines using only a confined read projection")
	companyWorkspaceGrant := options.Bool(companyWorkspaceGrantOption, false, "approve internal orders for the company workspace as the migration owner")
	publicHost := options.String("public-host", "", "public site host; with --portal-host, each host redirects the other's pages")
	portalHost := options.String("portal-host", "", "portal host; / opens the portal there")
	portalSettings := options.String("portal-settings-projection", "", "confined projected portal settings file for serving or one invitation")
	logoutURL := options.String("portal-upstream-logout-url", "", "release default for the upstream logout endpoint")
	logoutClientID := options.String("portal-upstream-logout-client-id", "", "release default for the upstream logout client ID")
	runtimeRole := options.String("runtime-role", "", "existing web login that the migration grants its runtime privileges")
	grantProjection := options.String("customer-grant-guard-projection", "", "run only the private identity grant guard using this confined projection")
	grantVerification := options.String("verify-customer-grant-guard-projection", "", "verify native customer grant guard registration from this confined projection")
	providerChecks := registerProviderCheckOptions(options)
	journalRegistration := options.String("register-customer-removal-journal-projection", "", "register the independent removal journal without serving requests")
	removalFixture := options.String("seed-paired-removal-fixture-projection", "", "write the fictional removal record for one isolated restore run")
	replayRemovals := options.String("replay-customer-removals-projection", "", "reapply confirmed removals while the restored services are held offline")
	identityPhase := registerIdentityPhaseOptions(options)
	portalInvite := registerPortalInviteOptions(options)
	if err := options.Parse(args); err != nil || options.NArg() != 0 {
		return errors.New("runtime arguments are invalid")
	}
	seen := map[string]int{}
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			name, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
			seen[name]++
		}
	}
	if seen[retentionCheckOption] != 0 {
		if seen[retentionCheckOption] != 1 || len(seen) != 1 || !validPackageIdentity() || ctx.Err() != nil || !clearPostgresEnvironment() {
			return runtimeapp.ErrCustomerRetention
		}
		report, err := runtimeapp.CheckCustomerRetention(ctx, *retentionCheck)
		return finishRetentionCheck("/dev/termination-log", writeRetentionCheck(output, report, err))
	}
	if handled, err := runProviderCheck(ctx, seen, providerChecks, output); handled {
		return err
	}
	if seen["customer-grant-guard-projection"] != 0 {
		return runCustomerGrantGuard(ctx, options, seen, *grantProjection, *listen, listenTCP)
	}
	if seen["verify-customer-grant-guard-projection"] != 0 {
		if seen["verify-customer-grant-guard-projection"] != 1 || len(seen) != 1 || !validPackageIdentity() || ctx.Err() != nil {
			return runtimeapp.ErrCustomerGrantGuard
		}
		if err := runtimeapp.VerifyCustomerGrantGuard(ctx, *grantVerification); err != nil {
			return err
		}
		_, err := fmt.Fprintln(output, "customer grant guard registration verified")
		return err
	}
	if seen["register-customer-removal-journal-projection"] != 0 {
		return registerCustomerRemovalJournal(ctx, seen, *journalRegistration, output)
	}
	if seen["seed-paired-removal-fixture-projection"] != 0 {
		return seedPairedRemovalFixture(ctx, seen, *removalFixture, output)
	}
	if seen["replay-customer-removals-projection"] != 0 {
		if seen["replay-customer-removals-projection"] != 1 || len(seen) != 1 || !validPackageIdentity() || ctx.Err() != nil || !clearPostgresEnvironment() {
			return runtimeapp.ErrConfig
		}
		receipt, err := runtimeapp.ReplayRestoredCustomerRemovals(ctx, *replayRemovals)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(output, "customer removal replay verified", receipt)
		return err
	}
	if identityPhase.selected(seen) {
		return identityPhase.run(ctx, options, seen, output)
	}
	if portalInvite.selected(seen) {
		return portalInvite.run(ctx, options, seen, *portalSettings, output)
	}
	if seen["retention-purge"] != 0 {
		return purgeRetention(ctx, seen, *retention, *migrationFile, *migrationProjection, output)
	}
	if seen[weeklyNumbersOption] != 0 {
		return weeklyNumbers(ctx, seen, *weekly, *migrationFile, *migrationProjection, "/dev/termination-log", output)
	}
	if seen[oldEnquiriesOption]+seen[mailboxOption] != 0 {
		return oldEnquiries(ctx, seen, *oldEnquiry, *migrationFile, *migrationProjection, *mailbox, "/dev/termination-log", output)
	}
	if seen[companyWorkspaceGrantOption] != 0 {
		return grantCompanyWorkspace(ctx, seen, *companyWorkspaceGrant, *migrationFile, *migrationProjection, output)
	}
	inputs := seen["migration-database-file"] + seen["migration-database-projection"]
	if seen["migrate"] > 1 || inputs > 1 || seen["runtime-role"] > 1 {
		return runtimeapp.ErrMigration
	}
	if *migrate || inputs != 0 || seen["runtime-role"] != 0 {
		projected := seen["migration-database-projection"] == 1
		input := *migrationFile
		if projected {
			input = *migrationProjection
		}
		allowed := *migrate && input != "" && (seen["runtime-role"] == 0 || *runtimeRole != "")
		options.Visit(func(option *flag.Flag) {
			if option.Name != "migrate" && option.Name != "migration-database-file" && option.Name != "migration-database-projection" && option.Name != "runtime-role" {
				allowed = false
			}
		})
		if !allowed || seen["migrate"] != 1 || inputs != 1 {
			return runtimeapp.ErrMigration
		}
		if !validPackageIdentity() {
			return errors.New("build a verified runtime package before starting")
		}
		if !clearPostgresEnvironment() {
			return runtimeapp.ErrMigration
		}
		if err := runtimeapp.MigrateDatabase(ctx, input, *runtimeRole, projected); err != nil {
			return err
		}
		_, err := fmt.Fprintln(output, "portal schema migration completed")
		return err
	}
	if !validHosts(*publicHost, *portalHost, seen) {
		return errors.New("host arguments are invalid")
	}
	var release webapp.ReleaseVersion
	if seen["release-version"] != 0 {
		if seen["release-version"] != 1 || *check || *version || *checkServing {
			return errors.New("release version arguments are invalid")
		}
		var err error
		release, err = webapp.ParseReleaseVersion(*releaseVersion)
		if err != nil {
			return err
		}
	}
	projected := seen["company-disclosure-projection"] != 0
	if projected && (seen["company-disclosure-projection"] != 1 || seen["company-disclosure-file"] != 0 || *projection == "" || *check || *version || publicProfile != "production-template") {
		return runtimeapp.ErrCompanyProjection
	}
	// Portal settings configure serving only; public checks and receipts never read them.
	settingsProjected := seen["portal-settings-projection"] != 0
	if settingsProjected && (seen["portal-settings-projection"] != 1 || *portalSettings == "" || *check || *version || *checkServing) {
		return runtimeapp.ErrPortalSettings
	}
	logoutDefaults := seen["portal-upstream-logout-url"] != 0 || seen["portal-upstream-logout-client-id"] != 0
	if logoutDefaults && (!settingsProjected || *portalHost == "" || seen["portal-upstream-logout-url"] != 1 ||
		seen["portal-upstream-logout-client-id"] != 1 || *logoutURL == "" || *logoutClientID == "") {
		return runtimeapp.ErrPortalSettings
	}
	if *check {
		artifact, err := loadPublic(*public)
		if err != nil {
			return err
		}
		if err := artifact.CheckScheduledTerms(); err != nil {
			return errors.New("the terms must be the same in every scheduled version")
		}
		_, err = fmt.Fprintln(output, artifact.Digest())
		return err
	}
	if !validPackageIdentity() {
		return errors.New("build a verified runtime package before starting")
	}
	if *version {
		return json.NewEncoder(output).Encode(struct{ Repository, SourceRevision, PublicDigest, Mode, PublicProfile string }{"devantler-tech/business-site", revision, publicDigest, buildMode, publicProfile})
	}
	artifact, err := loadPublic(*public)
	if err != nil || artifact.Digest() != publicDigest {
		return errors.New("public artifact does not match this runtime package")
	}
	if publicProfile == "production-template" {
		var input string
		if projected {
			input, err = runtimeapp.ReadProjectedCompanyDisclosure(*projection)
		} else {
			input, err = runtimeapp.ReadCompanyDisclosure(*disclosure)
		}
		if err != nil {
			return err
		}
		artifact, err = artifact.WithCompanyDisclosure(input)
		if err != nil {
			return errors.New("company disclosure is invalid")
		}
	} else if *disclosure != "" || artifact.HasCompanySlots() {
		return errors.New("public profile does not accept company disclosure")
	}
	if *checkServing {
		return json.NewEncoder(output).Encode(struct{ Repository, SourceRevision, PublicDigest, EffectivePublicDigest, PublicProfile string }{"devantler-tech/business-site", revision, publicDigest, artifact.Digest(), publicProfile})
	}
	artifact, err = artifact.WithReleaseVersion(release)
	if err != nil {
		return err
	}
	if settingsProjected {
		if err := runtimeapp.ApplyPortalSettingsProjection(*portalSettings); err != nil {
			return err
		}
	}
	cfg, err := runtimeapp.ReadConfig(os.Getenv)
	if err != nil {
		return err
	}
	if logoutDefaults {
		cfg, err = cfg.WithUpstreamLogoutDefaults(*logoutURL, *logoutClientID)
		if err != nil {
			return err
		}
	}
	if !cfg.FitsPortalHost(*portalHost) {
		return errors.New("portal callback does not match the portal host")
	}
	if *portalHost != "" {
		cfg = cfg.WithPublicHost(*publicHost)
	}
	cfg = cfg.WithOrderTerms(artifact).WithReleaseVersion(release)
	ctx = serving
	provider, err := runtimeapp.IdentityProvider(ctx, cfg)
	if err != nil {
		return err
	}
	api := isolated.NewAPI()
	defer func() {
		// These providers own no external resource. Shutdown revokes the
		// selected process gate before the SDK releases its bookkeeping.
		_ = api.Shutdown(context.Background())
	}()
	if err := api.SetProviderAndWait(ctx, provider); err != nil {
		return errors.New("identity gate is unavailable")
	}
	portal, closePortal, err := runtimeapp.Portal(ctx, cfg, api.NewClient())
	if err != nil {
		return err
	}
	defer closePortal()
	listener, err := listenTCP("tcp", *listen)
	if err != nil {
		return errors.New("runtime listener is unavailable")
	}
	defer func() {
		// Serve owns and closes the listener; this fallback may find it closed.
		_ = listener.Close()
	}()
	handler := artifact.Handler(portal)
	if *publicHost != "" || *portalHost != "" {
		handler = artifact.HostHandler(portal, webapp.Hosts{Public: *publicHost, Portal: *portalHost})
	}
	return runtimeapp.ServeReady(ctx, listener, handler, func() {
		_, _ = fmt.Fprintf(output, "runtime ready; listen=%s; private routes remain independently gated\n", listener.Addr())
	})
}

// validHosts accepts neither host or two distinct lowercase DNS names, each given once.
func validHosts(public, portal string, seen map[string]int) bool {
	if seen["public-host"] > 1 || seen["portal-host"] > 1 {
		return false
	}
	if public == "" && portal == "" {
		return true
	}
	name := regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)
	return name.MatchString(public) && name.MatchString(portal) && public != portal && portal != "www."+public
}

// validPackageIdentity applies the same source/profile receipt gate to both
// serving and one-shot jobs; neither an ordinary build nor an unknown variant runs.
func validPackageIdentity() bool {
	return regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(revision) && regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(publicDigest) && (buildMode == "release" || buildMode == "development") && (publicProfile == "default" || publicProfile == "production-template")
}

// main maps process termination to bounded HTTP shutdown and generic diagnostics.
func main() {
	// Ctrl+C stops the site at once. SIGTERM means that another version takes over.
	interrupted, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	ctx, cancel := signal.NotifyContext(interrupted, syscall.SIGTERM)
	serving, stopServing := runtimeapp.StopLater(interrupted, ctx, stopWait)
	err := runCommand(ctx, serving, os.Args[1:], os.Stdout, net.Listen)
	// Release signal registration on both outcomes before os.Exit, which skips defers.
	stopServing()
	cancel()
	stop()
	if errors.Is(err, errRetentionAction) {
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// clearPostgresEnvironment discards the PostgreSQL-prefixed ambient settings of
// an exclusive one-shot database process, never web startup, before the native
// parser can read an unrelated service/credential file. The parent host is
// unchanged.
func clearPostgresEnvironment() bool {
	for _, setting := range os.Environ() {
		name, _, _ := strings.Cut(setting, "=")
		if strings.HasPrefix(name, "PG") {
			if err := os.Unsetenv(name); err != nil {
				return false
			}
		}
	}
	return true
}

// migrationCommandInput requires one command and exactly one connection option.
func migrationCommandInput(seen map[string]int, command string, migrationFile, migrationProjection string) (string, bool, bool) {
	if len(seen) != 2 || seen[command] != 1 || seen["migration-database-file"]+seen["migration-database-projection"] != 1 {
		return "", false, false
	}
	projected := seen["migration-database-projection"] == 1
	if projected {
		return migrationProjection, true, migrationProjection != ""
	}
	return migrationFile, false, migrationFile != ""
}

// purgeRetention runs the exclusive retention purge as the migration role.
func purgeRetention(ctx context.Context, seen map[string]int, retention bool, migrationFile, migrationProjection string, output io.Writer) error {
	input, projected, valid := migrationCommandInput(seen, "retention-purge", migrationFile, migrationProjection)
	if !retention || !valid {
		return runtimeapp.ErrRetention
	}
	if !validPackageIdentity() {
		return errors.New("build a verified runtime package before starting")
	}
	if !clearPostgresEnvironment() {
		return runtimeapp.ErrRetention
	}
	clients, reports, err := runtimeapp.PurgeRetention(ctx, input, projected)
	if err != nil {
		if clients+reports > 0 {
			_, _ = fmt.Fprintf(output, "portal retention purge incomplete: %d former clients, %d closed content reports\n", clients, reports)
		}
		return err
	}
	_, err = fmt.Fprintf(output, "portal retention purge completed: %d former clients, %d closed content reports\n", clients, reports)
	return err
}

const companyWorkspaceGrantOption = "grant-company-workspace"

func grantCompanyWorkspace(ctx context.Context, seen map[string]int, enabled bool, migrationFile, migrationProjection string, output io.Writer) error {
	input, projected, valid := migrationCommandInput(seen, companyWorkspaceGrantOption, migrationFile, migrationProjection)
	if !enabled || !valid || !validPackageIdentity() || !clearPostgresEnvironment() {
		return runtimeapp.ErrCompanyWorkspaceGrant
	}
	if err := runtimeapp.GrantCompanyWorkspace(ctx, input, projected); err != nil {
		return err
	}
	_, err := fmt.Fprintln(output, "company workspace grant recorded")
	return err
}
