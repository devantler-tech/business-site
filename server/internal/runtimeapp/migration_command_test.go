package runtimeapp

import (
	"context"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/identity"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const migrationFixtureVersionCount = 182

// migrationCommandFixture creates only a uniquely named disposable database on
// the already validated loopback fixture, then exercises verified PostgreSQL TLS.
func migrationCommandFixture(t *testing.T) (string, *pgxpool.Pool, *url.URL) {
	t.Helper()
	return migrationCommandFixtureFrom(t, "template1")
}

// migrationCommandFixtureFrom is migrationCommandFixture, but its database starts
// as a copy of source. Nothing may be connected to source at that moment.
func migrationCommandFixtureFrom(t *testing.T, source string) (string, *pgxpool.Pool, *url.URL) {
	t.Helper()
	database := runtimeFixtureDatabase(t)
	adminURL := *database
	adminURL.Path = "/postgres"
	admin := migrationFixtureAdministrator(t, &adminURL)
	name := fmt.Sprintf("portal_migration_%d_%d", os.Getpid(), time.Now().UnixNano())
	quoted := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(t.Context(), "CREATE DATABASE "+quoted+" OWNER portal_migrator TEMPLATE "+pgx.Identifier{source}.Sanitize()); err != nil {
		t.Fatal("disposable migration database creation failed")
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP DATABASE "+quoted+" WITH (FORCE)"); err != nil {
			t.Error("owned migration database cleanup failed")
		}
	})
	database.Path = "/" + name
	database.User = url.UserPassword("portal_migrator", "fixture-only")
	pool, err := pgxpool.New(t.Context(), database.String())
	if err != nil {
		t.Fatal("disposable migration pool unavailable")
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(t.Context(), "REVOKE CREATE ON SCHEMA public FROM PUBLIC"); err != nil {
		t.Fatal("disposable schema authority preparation failed")
	}
	certificate := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(certificate.Close)
	database.Host = fixtureTLSDatabase(t, database.Host, certificate.TLS.Certificates[0])
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.TLS.Certificates[0].Certificate[0]}), 0600); err != nil {
		t.Fatal("migration fixture CA write failed")
	}
	query := database.Query()
	query.Set("sslmode", "verify-full")
	query.Set("sslrootcert", ca)
	database.RawQuery = query.Encode()
	file := filepath.Join(dir, "migration-database")
	if err := os.WriteFile(file, []byte(database.String()), 0600); err != nil {
		t.Fatal("migration fixture private file write failed")
	}
	return file, pool, database
}

// migrationFixtureAdministrator uses only the validated loopback fixture and
// closes after the later-registered owned database/role cleanup callbacks.
func migrationFixtureAdministrator(t *testing.T, database *url.URL) *pgx.Conn {
	t.Helper()
	adminURL := runtimeFixtureDatabase(t)
	adminURL.Path = database.Path
	adminURL.User = url.UserPassword("portal_fixture_owner", "fixture-only")
	admin, err := pgx.Connect(t.Context(), adminURL.String())
	if err != nil {
		t.Fatal("owned migration-fixture administrator unavailable")
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := admin.Close(ctx); err != nil {
			t.Error("owned migration-fixture administrator cleanup failed")
		}
	})
	return admin
}

// cleanupMigrationFixtureRole removes only a generated test role and its local
// disposable-database privileges before the administrator connection is closed.
func cleanupMigrationFixtureRole(t *testing.T, admin *pgx.Conn, role string) {
	t.Helper()
	quoted := pgx.Identifier{role}.Sanitize()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP OWNED BY "+quoted+"; DROP ROLE "+quoted); err != nil {
			t.Error("owned migration-fixture role cleanup failed")
		}
	})
}

// buildMigrationCommand binds the actual command to a source receipt. Migration
// has no public snapshot, browser listener or federation dependency to assemble.
func buildMigrationCommand(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "business-site")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, "-ldflags",
		"-X main.revision="+strings.Repeat("a", 40)+" -X main.publicDigest="+strings.Repeat("b", 64)+" -X main.buildMode=release", "./cmd/business-site")
	build.Dir = "../.."
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("actual migration command compilation failed: %s", output)
	}
	return binary
}

// runMigrationCommand filters private ambient configuration and bounds the
// owned child. Assertions observe its exit/output and actual durable side effects.
func runMigrationCommand(t *testing.T, binary string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, binary, args...)
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "PORTAL_") && !strings.HasPrefix(value, "portal-") {
			command.Env = append(command.Env, value)
		}
	}
	// An unrelated, incomplete browser configuration must never be consulted.
	command.Env = append(command.Env, "PORTAL_OIDC_ISSUER=https://unused.example.invalid")
	output, err := command.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatal("migration command exceeded its fixture deadline")
	}
	return string(output), err
}

// Initial, repeated and overlapping actual jobs must use the embedded ordered
// transaction, preserve records and reject ledger drift rather than reset it.
func TestActualExecutableMigration(t *testing.T) {
	file, pool, _ := migrationCommandFixture(t)
	binary := buildMigrationCommand(t)
	args := []string{"--migrate", "--migration-database-file", file}
	output, err := runMigrationCommand(t, binary, args...)
	if err != nil || output != "portal schema migration completed\n" {
		t.Fatal("actual command did not migrate the empty disposable database")
	}
	var count int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM portal_schema_version").Scan(&count); err != nil || count != migrationFixtureVersionCount {
		t.Fatal("actual command did not apply every embedded schema version")
	}
	if _, err := pool.Exec(t.Context(), "INSERT INTO portal_memberships VALUES('https://fixture.invalid','existing','client-existing','client',true)"); err != nil {
		t.Fatal("migration preservation fixture write failed")
	}
	var workers sync.WaitGroup
	for range 4 {
		workers.Go(func() {
			if output, err := runMigrationCommand(t, binary, args...); err != nil || output != "portal schema migration completed\n" {
				t.Error("overlapping migration job did not safely repeat")
			}
		})
	}
	workers.Wait()
	var preserved bool
	if err := pool.QueryRow(t.Context(), "SELECT EXISTS(SELECT 1 FROM portal_memberships WHERE subject='existing' AND client_id='client-existing' AND revoked)").Scan(&preserved); err != nil || !preserved {
		t.Fatal("migration repeat changed durable authority")
	}
	var original string
	if err := pool.QueryRow(t.Context(), "SELECT checksum FROM portal_schema_version WHERE version=6").Scan(&original); err != nil {
		t.Fatal("original migration ledger unavailable")
	}
	if _, err := pool.Exec(t.Context(), "UPDATE portal_schema_version SET checksum='changed' WHERE version=6"); err != nil {
		t.Fatal("migration drift fixture write failed")
	}
	if output, err := runMigrationCommand(t, binary, args...); err == nil || output != "portal schema migration failed\n" {
		t.Fatal("actual command accepted ledger drift or leaked private diagnostics")
	}
	unsupportedVersion := migrationFixtureVersionCount + 1
	if _, err := pool.Exec(t.Context(), "UPDATE portal_schema_version SET checksum=$1,version=$2 WHERE version=6", original, unsupportedVersion); err != nil {
		t.Fatal("unsupported version fixture write failed")
	}
	if output, err := runMigrationCommand(t, binary, args...); err == nil || output != "portal schema migration failed\n" {
		t.Fatal("actual command accepted an unsupported schema version")
	}
	var unchanged bool
	if err := pool.QueryRow(t.Context(), "SELECT EXISTS(SELECT 1 FROM portal_schema_version WHERE version=$2 AND checksum=$1) AND EXISTS(SELECT 1 FROM portal_memberships WHERE subject='existing' AND revoked)", original, unsupportedVersion).Scan(&unchanged); err != nil || !unchanged {
		t.Fatal("refused migration rewrote the ledger or existing record")
	}
}

// Actual jobs must refuse unsafe files, transport and privileges before any DDL.
// Reading the empty ledger independently catches an accidentally successful mode.
func TestActualMigrationRejectsUnsafeInputAndAuthority(t *testing.T) {
	file, pool, database := migrationCommandFixture(t)
	binary := buildMigrationCommand(t)
	for _, tc := range []struct {
		name, connection string
		mode             os.FileMode
	}{
		{"runtime role", migrationFixtureRole(database, "portal_runtime"), 0600},
		{"administrator", migrationFixtureRole(database, "portal_fixture_owner"), 0600},
		{"plaintext", strings.Replace(database.String(), "sslmode=verify-full", "sslmode=disable", 1), 0600},
		{"unverified TLS", strings.Replace(database.String(), "sslmode=verify-full", "sslmode=require", 1), 0600},
		{"malformed", "not a database connection", 0600},
		{"public file", database.String(), 0644},
		{"oversized", strings.Repeat("x", 16385), 0600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(file, []byte(tc.connection), tc.mode); err != nil {
				t.Fatal("unsafe migration fixture write failed")
			}
			// WriteFile preserves an existing mode; set the exact control explicitly.
			if err := os.Chmod(file, tc.mode); err != nil {
				t.Fatal("migration fixture mode failed")
			}
			if output, err := runMigrationCommand(t, binary, "--migrate", "--migration-database-file", file); err == nil || output != "portal schema migration failed\n" {
				t.Fatal("unsafe migration input was accepted or private data escaped")
			}
			var absent bool
			if err := pool.QueryRow(t.Context(), "SELECT to_regclass('public.portal_schema_version') IS NULL").Scan(&absent); err != nil || !absent {
				t.Fatal("refused migration changed the empty schema")
			}
		})
	}
}

// migrationFixtureRole changes only a generated fixture URL, never ambient credentials.
func migrationFixtureRole(database *url.URL, role string) string {
	connectionURL := *database
	connectionURL.User = url.UserPassword(role, "fixture-only")
	return connectionURL.String()
}

// An occupied transaction lock must fail within the job's fixed lock budget,
// leave no partial ledger, and allow a later explicit retry once released.
func TestActualMigrationLockWaitIsBounded(t *testing.T) {
	file, pool, _ := migrationCommandFixture(t)
	binary := buildMigrationCommand(t)
	lock, err := pool.Acquire(t.Context())
	if err != nil {
		t.Fatal("migration lock fixture unavailable")
	}
	defer lock.Release()
	if _, err := lock.Exec(t.Context(), "SELECT pg_advisory_lock(1869820517)"); err != nil {
		t.Fatal("migration lock fixture failed")
	}
	started := time.Now()
	output, err := runMigrationCommand(t, binary, "--migrate", "--migration-database-file", file)
	if err == nil || output != "portal schema migration failed\n" || time.Since(started) > 5*time.Second {
		t.Fatal("actual migration did not bound its occupied lock wait")
	}
	var absent bool
	if err := lock.QueryRow(t.Context(), "SELECT to_regclass('public.portal_schema_version') IS NULL").Scan(&absent); err != nil || !absent {
		t.Fatal("timed-out migration left a partial ledger")
	}
	if _, err := lock.Exec(t.Context(), "SELECT pg_advisory_unlock(1869820517)"); err != nil {
		t.Fatal("migration lock fixture release failed")
	}
	if output, err := runMigrationCommand(t, binary, "--migrate", "--migration-database-file", file); err != nil || output != "portal schema migration completed\n" {
		t.Fatal("bounded lock failure prevented a later explicit migration")
	}
}

// Schema creation alone is insufficient: broad or assumable roles must not be
// allowed to run the job. Only this test's generated role is changed or removed.
func TestActualMigrationRejectsBroaderRoleGrants(t *testing.T) {
	file, pool, database := migrationCommandFixture(t)
	binary := buildMigrationCommand(t)
	admin := migrationFixtureAdministrator(t, database)
	role := fmt.Sprintf("portal_migration_role_%d_%d", os.Getpid(), time.Now().UnixNano())
	quoted := pgx.Identifier{role}.Sanitize()
	if _, err := admin.Exec(t.Context(), "CREATE ROLE "+quoted+" LOGIN PASSWORD 'fixture-only' NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE NOREPLICATION NOINHERIT; GRANT CREATE ON SCHEMA public TO "+quoted); err != nil {
		t.Fatal("owned migration role creation failed")
	}
	cleanupMigrationFixtureRole(t, admin, role)
	if err := os.WriteFile(file, []byte(migrationFixtureRole(database, role)), 0600); err != nil {
		t.Fatal("migration role projection failed")
	}
	for _, tc := range []struct{ name, grant, revoke string }{
		{"superuser", "ALTER ROLE " + quoted + " SUPERUSER", "ALTER ROLE " + quoted + " NOSUPERUSER"},
		{"bypass", "ALTER ROLE " + quoted + " BYPASSRLS", "ALTER ROLE " + quoted + " NOBYPASSRLS"},
		{"database creation", "ALTER ROLE " + quoted + " CREATEDB", "ALTER ROLE " + quoted + " NOCREATEDB"},
		{"role creation", "ALTER ROLE " + quoted + " CREATEROLE", "ALTER ROLE " + quoted + " NOCREATEROLE"},
		{"replication", "ALTER ROLE " + quoted + " REPLICATION", "ALTER ROLE " + quoted + " NOREPLICATION"},
		{"assumable role", "GRANT pg_read_all_data TO " + quoted, "REVOKE pg_read_all_data FROM " + quoted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := admin.Exec(t.Context(), tc.grant); err != nil {
				t.Fatal("owned role authority control failed")
			}
			if output, err := runMigrationCommand(t, binary, "--migrate", "--migration-database-file", file); err == nil || output != "portal schema migration failed\n" {
				t.Error("broad migration authority was accepted or exposed")
			}
			if _, err := admin.Exec(t.Context(), tc.revoke); err != nil {
				t.Fatal("owned role authority restoration failed")
			}
			var absent bool
			if err := pool.QueryRow(t.Context(), "SELECT to_regclass('public.portal_schema_version') IS NULL").Scan(&absent); err != nil || !absent {
				t.Fatal("refused role modified the schema")
			}
		})
	}
}

// Request/process cancellation must beat the longer SQL lock bound and leave
// no partial migration, not merely return a cancelled context after committing.
func TestMigrationCancellationInterruptsActualLockWait(t *testing.T) {
	file, pool, _ := migrationCommandFixture(t)
	lock, err := pool.Acquire(t.Context())
	if err != nil {
		t.Fatal("cancellation lock fixture unavailable")
	}
	defer lock.Release()
	if _, err := lock.Exec(t.Context(), "SELECT pg_advisory_lock(1869820517)"); err != nil {
		t.Fatal("cancellation lock fixture failed")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	started := time.Now()
	if err := MigrateDatabase(ctx, file, "", false); err != ErrMigration || time.Since(started) > 750*time.Millisecond {
		t.Fatal("migration job ignored operation cancellation")
	}
	var absent bool
	if err := lock.QueryRow(t.Context(), "SELECT to_regclass('public.portal_schema_version') IS NULL").Scan(&absent); err != nil || !absent {
		t.Fatal("cancelled migration left a partial ledger")
	}
	if _, err := lock.Exec(t.Context(), "SELECT pg_advisory_unlock(1869820517)"); err != nil {
		t.Fatal("cancellation fixture unlock failed")
	}
}

// A partial DSN must not borrow a real target or credential from ambient PG
// settings. The control sets only this fixture's destination and verifies no DDL.
func TestMigrationRefusesAmbientAndOverriddenConnectionIdentity(t *testing.T) {
	file, pool, database := migrationCommandFixture(t)
	binary := buildMigrationCommand(t)
	password, _ := database.User.Password()
	for key, value := range map[string]string{
		"PGHOST": database.Hostname(), "PGPORT": database.Port(), "PGUSER": database.User.Username(),
		"PGPASSWORD": password, "PGDATABASE": strings.TrimPrefix(database.Path, "/"),
		"PGSSLMODE": "verify-full", "PGSSLROOTCERT": database.Query().Get("sslrootcert"),
	} {
		t.Setenv(key, value)
	}
	for _, connection := range []string{"sslmode=verify-full", "postgres://" + database.Host + database.Path + "?" + database.RawQuery} {
		if err := os.WriteFile(file, []byte(connection), 0600); err != nil {
			t.Fatal("partial migration projection failed")
		}
		if output, err := runMigrationCommand(t, binary, "--migrate", "--migration-database-file", file); err == nil || output != "portal schema migration failed\n" {
			t.Fatal("partial connection borrowed ambient identity or target")
		}
		var absent bool
		if err := pool.QueryRow(t.Context(), "SELECT to_regclass('public.portal_schema_version') IS NULL").Scan(&absent); err != nil || !absent {
			t.Fatal("partial connection modified the schema")
		}
	}
	for _, key := range []string{"host", "port", "dbname", "user", "password", "options", "service"} {
		connectionURL := *database
		query := connectionURL.Query()
		query.Set(key, "unintended")
		connectionURL.RawQuery = query.Encode()
		if err := os.WriteFile(file, []byte(connectionURL.String()), 0600); err != nil {
			t.Fatal("overridden migration projection failed")
		}
		if output, err := runMigrationCommand(t, binary, "--migrate", "--migration-database-file", file); err == nil || output != "portal schema migration failed\n" {
			t.Fatal("query override changed migration identity or startup parameters")
		}
	}
}

// File parsing must reject a certificate pipe and ignore an ambient service
// pipe before either can defeat the job's operation deadline.
func TestMigrationBoundsTLSAndAmbientServiceFiles(t *testing.T) {
	for _, ambient := range []bool{false, true} {
		t.Run(fmt.Sprintf("ambient-%t", ambient), func(t *testing.T) {
			file, pool, database := migrationCommandFixture(t)
			binary := buildMigrationCommand(t)
			pipe := filepath.Join(t.TempDir(), "unreadable.pipe")
			if err := syscall.Mkfifo(pipe, 0600); err != nil {
				t.Fatal("owned file-boundary fixture creation failed")
			}
			if ambient {
				t.Setenv("PGSERVICE", "unintended")
				t.Setenv("PGSERVICEFILE", pipe)
				if err := os.Chmod(database.Query().Get("sslrootcert"), 0644); err != nil {
					t.Fatal("public certificate permissions fixture failed")
				}
			} else {
				query := database.Query()
				query.Set("sslrootcert", pipe)
				database.RawQuery = query.Encode()
				if err := os.WriteFile(file, []byte(database.String()), 0600); err != nil {
					t.Fatal("owned certificate projection failed")
				}
			}
			started := time.Now()
			output, err := runMigrationCommand(t, binary, "--migrate", "--migration-database-file", file)
			if time.Since(started) > 2*time.Second {
				t.Fatal("file parsing blocked before the database deadline")
			}
			if ambient {
				if err != nil || output != "portal schema migration completed\n" {
					t.Fatal("explicit connection inherited ambient service-file access")
				}
				var versions int
				if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM portal_schema_version").Scan(&versions); err != nil || versions != migrationFixtureVersionCount {
					t.Fatal("explicit migration did not apply every embedded schema version")
				}
			} else {
				if err == nil || output != "portal schema migration failed\n" {
					t.Fatal("non-regular certificate input was not refused privately")
				}
				var absent bool
				if err := pool.QueryRow(t.Context(), "SELECT to_regclass('public.portal_schema_version') IS NULL").Scan(&absent); err != nil || !absent {
					t.Fatal("refused certificate input modified the schema")
				}
			}
		})
	}
}

// Trust material has its own size boundary; ordinary public certificate
// permissions never relax the separate private connection-file requirement.
func TestMigrationCertificateSizeBoundary(t *testing.T) {
	file := filepath.Join(t.TempDir(), "trust-material")
	for _, size := range []int{65536, 65537, 0} {
		content := strings.Repeat("a", size)
		if err := os.WriteFile(file, []byte(content), 0644); err != nil {
			t.Fatal("certificate size fixture failed")
		}
		certificate, err := migrationCertificate(file)
		if size == 65536 {
			if err != nil || string(certificate) != content {
				t.Fatal("complete bounded public certificate bytes were changed")
			}
		} else if err != ErrMigration || certificate != nil {
			t.Fatal("empty or oversized certificate bytes were accepted")
		}
	}
	if err := os.WriteFile(file, []byte("trust material"), 0644); err != nil {
		t.Fatal("certificate integrity fixture failed")
	}
	if err := os.Chmod(file, 0666); err != nil {
		t.Fatal("writable certificate permissions fixture failed")
	}
	if certificate, err := migrationCertificate(file); err != ErrMigration || certificate != nil {
		t.Fatal("untrusted writable certificate material was accepted")
	}
}

// A protected leaf file cannot establish trust when a selected parent permits
// replacement. Observe the compiled job and independently verify no DDL.
func TestActualMigrationRejectsReplaceableInputPaths(t *testing.T) {
	for _, input := range []string{"certificate", "connection"} {
		t.Run(input, func(t *testing.T) {
			file, pool, database := migrationCommandFixture(t)
			binary := buildMigrationCommand(t)
			parent := filepath.Join(t.TempDir(), "replaceable")
			if err := os.Mkdir(parent, 0700); err != nil {
				t.Fatal("owned path-boundary fixture creation failed")
			}
			if err := os.Chmod(parent, 0777); err != nil {
				t.Fatal("replaceable parent fixture permissions failed")
			}
			if input == "certificate" {
				certificate, err := os.ReadFile(database.Query().Get("sslrootcert"))
				if err != nil {
					t.Fatal("owned certificate fixture unavailable")
				}
				ca := filepath.Join(parent, "ca.pem")
				if err := os.WriteFile(ca, certificate, 0644); err != nil {
					t.Fatal("owned replaceable certificate fixture failed")
				}
				query := database.Query()
				query.Set("sslrootcert", ca)
				database.RawQuery = query.Encode()
			} else {
				file = filepath.Join(parent, "migration-database")
			}
			if err := os.WriteFile(file, []byte(database.String()), 0600); err != nil {
				t.Fatal("owned replaceable connection fixture failed")
			}
			if output, err := runMigrationCommand(t, binary, "--migrate", "--migration-database-file", file); err == nil || output != "portal schema migration failed\n" {
				t.Fatal("actual migration accepted a replaceable input path")
			}
			var absent bool
			if err := pool.QueryRow(t.Context(), "SELECT to_regclass('public.portal_schema_version') IS NULL").Scan(&absent); err != nil || !absent {
				t.Fatal("refused replaceable input path modified the schema")
			}
		})
	}
}

// The production projection shape remains supported for both inputs, while the
// command still operates only on this test's uniquely named disposable database.
func TestActualMigrationAcceptsConfinedProjection(t *testing.T) {
	_, pool, database := migrationCommandFixture(t)
	binary := buildMigrationCommand(t)
	certificate, err := os.ReadFile(database.Query().Get("sslrootcert"))
	if err != nil {
		t.Fatal("owned projected certificate source unavailable")
	}
	dir := t.TempDir()
	version := filepath.Join(dir, "version")
	if err := os.Mkdir(version, 0700); err != nil {
		t.Fatal("owned projection generation failed")
	}
	if err := os.Symlink("version", filepath.Join(dir, "..data")); err != nil {
		t.Fatal("owned projection generation link failed")
	}
	for _, name := range []string{"ca.pem", "migration-database"} {
		if err := os.Symlink("..data/"+name, filepath.Join(dir, name)); err != nil {
			t.Fatal("owned projection entry link failed")
		}
	}
	if err := os.WriteFile(filepath.Join(version, "ca.pem"), certificate, 0644); err != nil {
		t.Fatal("owned projected trust material failed")
	}
	query := database.Query()
	query.Set("sslrootcert", filepath.Join(dir, "ca.pem"))
	database.RawQuery = query.Encode()
	if err := os.WriteFile(filepath.Join(version, "migration-database"), []byte(database.String()+"\n"), 0600); err != nil {
		t.Fatal("owned projected private connection failed")
	}
	if output, err := runMigrationCommand(t, binary, "--migrate", "--migration-database-file", filepath.Join(dir, "migration-database")); err != nil || output != "portal schema migration completed\n" {
		t.Fatal("actual job refused trusted confined projected inputs")
	}
	var versions int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM portal_schema_version").Scan(&versions); err != nil || versions != migrationFixtureVersionCount {
		t.Fatal("actual projected-input migration did not apply every version")
	}
}

// The package's Kubernetes Job reads its connection from a Secret projection
// that the kubelet writes 0440 root:<fsGroup>. The compiled job migrates through
// --migration-database-projection, and the strict file option refuses the same file.
// The retention purge reads the same projection.
func TestActualMigrationAcceptsKubeletProjection(t *testing.T) {
	_, pool, database := migrationCommandFixture(t)
	dir, version := kubeletProjection(t, "ca.crt", "database-url")
	trust, err := os.ReadFile(database.Query().Get("sslrootcert"))
	if err != nil {
		t.Fatal("owned CA source for the kubelet-shaped projection unavailable")
	}
	query := database.Query()
	query.Set("sslrootcert", filepath.Join(dir, "ca.crt"))
	database.RawQuery = query.Encode()
	binary := buildMigrationCommand(t)
	for name, content := range map[string][]byte{"ca.crt": trust, "database-url": []byte(database.String())} {
		file := filepath.Join(version, name)
		if err := os.WriteFile(file, content, 0400); err != nil || os.Chown(file, -1, os.Getegid()) != nil || os.Chmod(file, 0440) != nil {
			t.Fatal("owned kubelet-shaped projection failed")
		}
	}
	connection := filepath.Join(dir, "database-url")
	if output, err := runMigrationCommand(t, binary, "--migrate", "--migration-database-file", connection); err == nil || output != "portal schema migration failed\n" {
		t.Fatal("strict private-file option accepted a group-readable projection")
	}
	if output, err := runMigrationCommand(t, binary, "--migrate", "--migration-database-projection", connection); err != nil || output != "portal schema migration completed\n" {
		t.Fatal("actual job refused the kubelet-shaped projection")
	}
	var versions int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM portal_schema_version").Scan(&versions); err != nil || versions != migrationFixtureVersionCount {
		t.Fatal("projected migration did not apply every version")
	}
	if output, err := runMigrationCommand(t, binary, "--retention-purge", "--migration-database-file", connection); err == nil || output != "portal retention purge failed\n" {
		t.Fatal("strict private-file option accepted a group-readable projection for the purge")
	}
	if output, err := runMigrationCommand(t, binary, "--retention-purge", "--migration-database-projection", connection); err != nil || output != "portal retention purge completed: 0 former clients, 0 closed content reports\n" {
		t.Fatalf("the purge refused the kubelet-shaped projection: %q", output)
	}
}

// A current ledger is not permission to report success with a non-owning role.
// Each control changes only its uniquely named, fully migrated disposable store.
func TestActualMigrationRequiresExistingRelationOwnership(t *testing.T) {
	// The executable is immutable; each control still owns a new database and process.
	binary := buildMigrationCommand(t)
	// Migrate one store and give each control its own copy of it. Migrating again
	// for every control would cost more time with each new table.
	sourceFile, source, sourceDatabase := migrationCommandFixture(t)
	if output, err := runMigrationCommand(t, binary, "--migrate", "--migration-database-file", sourceFile); err != nil || output != "portal schema migration completed\n" {
		t.Fatal("owned complete-schema fixture migration failed")
	}
	if _, err := source.Exec(t.Context(), "INSERT INTO portal_memberships VALUES('https://fixture.invalid','retained','client-retained','client',true)"); err != nil {
		t.Fatal("owned schema-preservation fixture failed")
	}
	source.Close()
	sourceName := strings.TrimPrefix(sourceDatabase.Path, "/")
	// An unchanged copy still migrates, so each refusal below comes from its change.
	unchanged, _, _ := migrationCommandFixtureFrom(t, sourceName)
	if output, err := runMigrationCommand(t, binary, "--migrate", "--migration-database-file", unchanged); err != nil || output != "portal schema migration completed\n" {
		t.Fatal("actual job refused an unchanged copy of the migrated store")
	}
	// Question history references the lease, and two functions take its row
	// type. Name each dependency so an unexpected one still fails the fixture.
	const dropWorkApprovalTables = `DROP TABLE portal_work_replies,portal_question_reviews,portal_question_drafts;
DROP FUNCTION public.portal_work_pace_lease_end(public.portal_work_leases,timestamptz);
DROP FUNCTION public.portal_reported_fix_current(public.portal_work_leases,timestamptz);
DROP TABLE portal_work_leases,portal_work_current,portal_work_revocations,portal_work_approvals`
	for _, relation := range []string{"missing expiry warnings", "missing expiry receipts", "wrong credential", "missing invoices", "missing credits", "missing membership history", "missing work approvals", "missing orders", "missing hosted websites", "missing hosted domains", "renamed Pace receipts", "renamed offer emails", "offer emails as a view", "renamed invoice emails", "disabled membership recorder", "missing incarnation recorder", "wrong membership recorder owner", "portal_work_approvals", "portal_work_revocations", "portal_work_current", "portal_work_lease_slot", "portal_work_leases", "portal_membership_transitions", "portal_credit_transfers", "portal_credit_revisions", "portal_invoices", "portal_schema_version", "portal_login_attempts", "portal_invitations", "portal_memberships", "portal_sessions", "portal_contacts", "portal_requests", "portal_proposals", "portal_proposal_visibility", "portal_proposal_reviews", "portal_proposal_acceptances", "portal_consent_key", "portal_consent_event", "portal_consent_hash", "portal_orders", "portal_order_charges", "portal_numina_contacts", "portal_card_checkouts", "portal_earlier_order_ends", "portal_earlier_card_cancellations", "portal_stripe_events", "portal_hosting_notice_receipts", "portal_hosting_notice_decisions", "portal_hosting_notice_outcomes", "portal_hosting_notice_statements", "portal_hosting_notice_follow_ups", "portal_pace_notice_receipts"} {
		t.Run(relation, func(t *testing.T) {
			file, pool, database := migrationCommandFixtureFrom(t, sourceName)
			admin := migrationFixtureAdministrator(t, database)
			connection := database.String()
			switch relation {
			case "wrong credential":
				role := fmt.Sprintf("portal_migration_reader_%d_%d", os.Getpid(), time.Now().UnixNano())
				quoted := pgx.Identifier{role}.Sanitize()
				if _, err := admin.Exec(t.Context(), "CREATE ROLE "+quoted+" LOGIN PASSWORD 'fixture-only' NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE NOREPLICATION NOINHERIT; GRANT USAGE,CREATE ON SCHEMA public TO "+quoted+"; GRANT SELECT ON ALL TABLES IN SCHEMA public TO "+quoted); err != nil {
					t.Fatal("owned wrong-credential role fixture failed")
				}
				cleanupMigrationFixtureRole(t, admin, role)
				connection = migrationFixtureRole(database, role)
			case "missing expiry warnings", "missing expiry receipts":
				table := "portal_account_expiry_warnings"
				if relation == "missing expiry receipts" {
					table = "portal_account_expiry_receipts"
				}
				if _, err := pool.Exec(t.Context(), "DROP TABLE "+pgx.Identifier{table}.Sanitize()); err != nil {
					t.Fatal("missing expiry table fixture", err)
				}
			case "missing invoices":
				if _, err := pool.Exec(t.Context(), dropWorkApprovalTables+`,portal_credit_revisions,portal_credit_transfers,portal_invoices`); err != nil {
					t.Fatal("owned missing-table fixture failed", err)
				}
			case "missing credits":
				if _, err := pool.Exec(t.Context(), `DROP TABLE portal_credit_revisions`); err != nil {
					t.Fatal("owned missing-credit-table fixture failed", err)
				}
			case "missing membership history":
				if _, err := pool.Exec(t.Context(), `DROP TABLE portal_work_current,portal_work_revocations,portal_work_approvals,portal_membership_transitions CASCADE`); err != nil {
					t.Fatal("owned missing-membership-history fixture failed", err)
				}
			case "missing work approvals":
				if _, err := pool.Exec(t.Context(), dropWorkApprovalTables); err != nil {
					t.Fatal("owned missing-work-approval fixture failed", err)
				}
			case "missing orders":
				if _, err := pool.Exec(t.Context(), `DROP TABLE portal_charge_reversals,portal_card_cancellations,portal_order_ends,portal_card_checkouts,portal_order_charges,portal_orders CASCADE`); err != nil {
					t.Fatal("owned missing-order fixture failed", err)
				}
			case "missing hosted websites":
				if _, err := pool.Exec(t.Context(), `DROP TABLE portal_hosted_websites`); err != nil {
					t.Fatal("owned missing-website fixture failed", err)
				}
			case "missing hosted domains":
				if _, err := pool.Exec(t.Context(), `DROP TABLE portal_hosted_domains`); err != nil {
					t.Fatal("owned missing-hosted-domain fixture failed", err)
				}
			case "renamed Pace receipts":
				if _, err := pool.Exec(t.Context(), `ALTER TABLE portal_pace_notice_receipts RENAME TO portal_pace_notice_receipts_old`); err != nil {
					t.Fatal("owned renamed-receipts fixture failed", err)
				}
			case "renamed offer emails":
				if _, err := pool.Exec(t.Context(), `ALTER TABLE portal_offer_mails RENAME TO portal_offer_mails_old`); err != nil {
					t.Fatal("owned renamed-offer-emails fixture failed", err)
				}
			case "offer emails as a view":
				if _, err := pool.Exec(t.Context(), `ALTER TABLE portal_offer_mails RENAME TO portal_offer_mails_old; CREATE VIEW portal_offer_mails AS SELECT * FROM portal_offer_mails_old`); err != nil {
					t.Fatal("owned offer-emails-view fixture failed", err)
				}
			case "renamed invoice emails":
				if _, err := pool.Exec(t.Context(), `ALTER TABLE portal_invoice_mails RENAME TO portal_invoice_mails_old`); err != nil {
					t.Fatal("owned renamed-invoice-emails fixture failed", err)
				}
			case "disabled membership recorder":
				if _, err := pool.Exec(t.Context(), `ALTER TABLE portal_memberships DISABLE TRIGGER portal_membership_transition`); err != nil {
					t.Fatal("owned disabled-recorder fixture failed", err)
				}
			case "missing incarnation recorder":
				if _, err := pool.Exec(t.Context(), `DROP TRIGGER portal_membership_incarnation ON portal_memberships`); err != nil {
					t.Fatal("owned missing-recorder fixture failed", err)
				}
			case "wrong membership recorder owner":
				if _, err := admin.Exec(t.Context(), `ALTER FUNCTION portal_record_membership_transition() OWNER TO portal_fixture_owner`); err != nil {
					t.Fatal("owned wrong-recorder-owner fixture failed", err)
				}
			default:
				quoted := pgx.Identifier{"public", relation}.Sanitize()
				kind := "TABLE"
				if strings.HasPrefix(relation, "portal_consent_") {
					kind = "DOMAIN"
				}
				if _, err := admin.Exec(t.Context(), "ALTER "+kind+" "+quoted+" OWNER TO portal_fixture_owner; GRANT SELECT ON ALL TABLES IN SCHEMA public TO portal_migrator"); err != nil {
					t.Fatal("owned partial-ownership fixture failed")
				}
			}
			if err := os.WriteFile(file, []byte(connection), 0600); err != nil {
				t.Fatal("owned migration-authority projection failed")
			}
			if output, err := runMigrationCommand(t, binary, "--migrate", "--migration-database-file", file); err == nil || output != "portal schema migration failed\n" {
				t.Error("actual job reported success without owning the managed schema")
			}
			var preserved bool
			if err := admin.QueryRow(t.Context(), "SELECT (SELECT count(*) FROM portal_schema_version)=$1 AND EXISTS(SELECT 1 FROM portal_memberships WHERE subject='retained' AND revoked)", migrationFixtureVersionCount).Scan(&preserved); err != nil || !preserved {
				t.Fatal("ownership refusal changed the ledger or retained record")
			}
		})
	}
}

// The compiled job's --runtime-role grants exactly the documented web privileges
// in the migration transaction. identity.CheckRuntimeRole, the web startup gate,
// refuses the role without them and accepts it afterward; repeats converge.
func TestActualMigrationGrantsRuntimeRole(t *testing.T) {
	file, pool, database := migrationCommandFixture(t)
	binary := buildMigrationCommand(t)
	runtimeURL := runtimeFixtureDatabase(t)
	runtimeURL.Path = database.Path
	runtime, err := pgxpool.New(t.Context(), runtimeURL.String())
	if err != nil {
		t.Fatal("disposable runtime pool unavailable")
	}
	t.Cleanup(runtime.Close)
	// Without PUBLIC's default schema usage, only the job's explicit grant admits the web role.
	if _, err := pool.Exec(t.Context(), "REVOKE USAGE ON SCHEMA public FROM PUBLIC"); err != nil {
		t.Fatal("disposable schema usage preparation failed")
	}
	args := []string{"--migrate", "--migration-database-file", file}
	// The migration login, an administrator, an absent role, an invalid name,
	// a predefined role and PUBLIC are refused. Those reaching SQL fail inside
	// the migration transaction, so no partial schema or grant remains.
	for _, role := range []string{"portal_migrator", "portal_fixture_owner", "portal_absent_runtime", "portal_preview_web", "Portal_Runtime", "pg_monitor", "public"} {
		if output, err := runMigrationCommand(t, binary, append(args, "--runtime-role", role)...); err == nil || output != "portal schema migration failed\n" {
			t.Fatalf("ineligible runtime role %s was accepted or exposed", role)
		}
		var absent bool
		if err := pool.QueryRow(t.Context(), "SELECT to_regclass('public.portal_schema_version') IS NULL").Scan(&absent); err != nil || !absent {
			t.Fatal("refused runtime role left a partial migration")
		}
	}
	if output, err := runMigrationCommand(t, binary, args...); err != nil || output != "portal schema migration completed\n" {
		t.Fatal("ordinary migration without a runtime role failed")
	}
	if identity.CheckRuntimeRole(t.Context(), runtime) == nil {
		t.Fatal("a web role without grants passed the runtime check")
	}
	if identity.CheckSchemaCurrent(t.Context(), runtime) == nil {
		t.Fatal("a web role that cannot read the ledger passed the schema check")
	}
	for range 2 {
		if output, err := runMigrationCommand(t, binary, append(args, "--runtime-role", "portal_runtime")...); err != nil || output != "portal schema migration completed\n" {
			t.Fatal("migration with an eligible runtime role failed")
		}
		if err := identity.CheckRuntimeRole(t.Context(), runtime); err != nil {
			t.Fatal("granted web role failed the runtime check")
		}
		if err := identity.CheckSchemaCurrent(t.Context(), runtime); err != nil {
			t.Fatal("granted web role failed the schema check after its migration")
		}
	}
	// Broader earlier grants converge back to the documented set on the next job.
	if _, err := pool.Exec(t.Context(), `GRANT UPDATE ON portal_requests,portal_appointment_revisions,portal_work_queue_revision,portal_project_progress,portal_project_handoffs,portal_project_feedback TO portal_runtime;
 GRANT EXECUTE ON FUNCTION public.portal_lock_work_queue_revision(bigint) TO portal_runtime WITH GRANT OPTION;
 GRANT EXECUTE ON FUNCTION public.portal_confirm_project_handoff(text,text,text,text,uuid,bigint,bigint,text,text) TO portal_runtime WITH GRANT OPTION;
 GRANT EXECUTE ON FUNCTION public.portal_record_project_feedback(text,text,text,text,uuid,bigint,text,text) TO portal_runtime WITH GRANT OPTION;
 GRANT EXECUTE ON FUNCTION public.portal_order_work_start(text,text,text,text,text,uuid) TO portal_runtime WITH GRANT OPTION;
 GRANT EXECUTE ON FUNCTION public.portal_operator_wait_timing(text,timestamptz,timestamptz,text,text,uuid) TO portal_runtime WITH GRANT OPTION;
 GRANT EXECUTE ON FUNCTION public.portal_technical_hold_timing(text,timestamptz,timestamptz,text,text,uuid) TO portal_runtime WITH GRANT OPTION;
 GRANT EXECUTE ON FUNCTION public.portal_technical_hold_request_minutes(text,text,text,text,text,uuid) TO portal_runtime WITH GRANT OPTION;
 GRANT EXECUTE ON FUNCTION public.portal_completed_work_holds(text,text,timestamptz,timestamptz,text) TO portal_runtime;
 GRANT EXECUTE ON FUNCTION public.portal_project_handoff_ready_at(text,text,bigint,text,text,uuid) TO portal_runtime WITH GRANT OPTION;
 GRANT EXECUTE ON FUNCTION public.portal_validate_work_lease_window() TO portal_runtime;
 GRANT ALL ON portal_work_pauses,portal_agent_mails TO portal_runtime;
 GRANT EXECUTE ON FUNCTION public.portal_set_work_pause(text,text,text,uuid,text,bigint,text,boolean),public.portal_agent_notices() TO portal_runtime WITH GRANT OPTION;
 GRANT UPDATE,DELETE ON portal_earlier_order_ends,portal_earlier_card_cancellations TO portal_runtime;
 GRANT UPDATE,DELETE ON portal_hosted_websites TO portal_runtime;
 GRANT UPDATE(client_id),DELETE ON portal_hosted_domains TO portal_runtime;
 GRANT TRUNCATE ON portal_sessions TO portal_runtime`); err != nil {
		t.Fatal("broader grant fixture failed")
	}
	if identity.CheckRuntimeRole(t.Context(), runtime) == nil {
		t.Fatal("broader web privileges passed the runtime check")
	}
	if output, err := runMigrationCommand(t, binary, append(args, "--runtime-role", "portal_runtime")...); err != nil || output != "portal schema migration completed\n" {
		t.Fatal("repeat migration did not reset runtime privileges")
	}
	var exact bool
	if err := pool.QueryRow(t.Context(), `SELECT NOT has_table_privilege('portal_runtime','portal_sessions','TRUNCATE')
 AND NOT has_table_privilege('portal_runtime','portal_requests','UPDATE')
 AND has_table_privilege('portal_runtime','portal_schema_version','SELECT')
 AND NOT has_table_privilege('portal_runtime','portal_schema_version','INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER,MAINTAIN')
 AND has_table_privilege('portal_runtime','portal_work_queue_revision','SELECT')
 AND NOT has_table_privilege('portal_runtime','portal_work_queue_revision','INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER,MAINTAIN')
 AND has_function_privilege('portal_runtime','public.portal_lock_work_queue_revision(bigint)','EXECUTE')
 AND NOT has_function_privilege('portal_runtime','public.portal_lock_work_queue_revision(bigint)','EXECUTE WITH GRANT OPTION')
 AND NOT has_function_privilege('portal_runtime','public.portal_validate_work_lease_window()','EXECUTE')
 AND has_table_privilege('portal_runtime','portal_order_charges','UPDATE')
 AND NOT has_table_privilege('portal_runtime','portal_orders','UPDATE')
 AND NOT has_table_privilege('portal_runtime','portal_numina_contacts','DELETE')
 AND has_table_privilege('portal_runtime','portal_card_checkouts','UPDATE')
 AND NOT has_table_privilege('portal_runtime','portal_stripe_events','UPDATE')
 AND has_table_privilege('portal_runtime','portal_order_ends','INSERT')
 AND has_table_privilege('portal_runtime','portal_earlier_order_ends','SELECT')
 AND has_table_privilege('portal_runtime','portal_earlier_order_ends','INSERT')
 AND NOT has_table_privilege('portal_runtime','portal_earlier_order_ends','UPDATE,DELETE')
 AND has_table_privilege('portal_runtime','portal_earlier_card_cancellations','SELECT')
 AND has_table_privilege('portal_runtime','portal_earlier_card_cancellations','INSERT')
 AND NOT has_table_privilege('portal_runtime','portal_earlier_card_cancellations','UPDATE,DELETE')
 AND NOT has_table_privilege('portal_runtime','portal_charge_reversals','UPDATE')
 AND has_table_privilege('portal_runtime','portal_operator_audit','INSERT')
 AND NOT has_table_privilege('portal_runtime','portal_operator_audit','DELETE')
 AND has_table_privilege('portal_runtime','portal_service_fulfillments','INSERT')
 AND NOT has_table_privilege('portal_runtime','portal_service_fulfillments','UPDATE,DELETE')
 AND has_table_privilege('portal_runtime','portal_service_consumers','INSERT')
 AND NOT has_table_privilege('portal_runtime','portal_service_consumers','UPDATE,DELETE')
 AND has_table_privilege('portal_runtime','portal_appointment_reservations','SELECT')
 AND has_table_privilege('portal_runtime','portal_appointment_reservations','INSERT')
 AND NOT has_table_privilege('portal_runtime','portal_appointment_reservations','UPDATE,DELETE')
 AND has_table_privilege('portal_runtime','portal_appointment_revisions','SELECT')
 AND has_table_privilege('portal_runtime','portal_appointment_revisions','INSERT')
 AND NOT has_table_privilege('portal_runtime','portal_appointment_revisions','UPDATE,DELETE')
 AND has_table_privilege('portal_runtime','portal_project_progress','SELECT')
 AND has_table_privilege('portal_runtime','portal_project_progress','INSERT')
 AND NOT has_table_privilege('portal_runtime','portal_project_progress','UPDATE,DELETE')
 AND has_table_privilege('portal_runtime','portal_hosted_websites','SELECT')
 AND has_table_privilege('portal_runtime','portal_hosted_websites','INSERT')
 AND has_column_privilege('portal_runtime','portal_hosted_websites','address','UPDATE')
 AND has_column_privilege('portal_runtime','portal_hosted_websites','result','UPDATE')
 AND NOT has_column_privilege('portal_runtime','portal_hosted_websites','client_id','UPDATE')
 AND NOT has_table_privilege('portal_runtime','portal_hosted_websites','UPDATE,DELETE')
 AND has_table_privilege('portal_runtime','portal_hosted_domains','SELECT')
 AND has_table_privilege('portal_runtime','portal_hosted_domains','INSERT')
 AND has_column_privilege('portal_runtime','portal_hosted_domains','domain','UPDATE')
 AND has_column_privilege('portal_runtime','portal_hosted_domains','www_state','UPDATE')
 AND NOT has_column_privilege('portal_runtime','portal_hosted_domains','client_id','UPDATE')
 AND NOT has_column_privilege('portal_runtime','portal_hosted_domains','request_id','UPDATE')
 AND NOT has_table_privilege('portal_runtime','portal_hosted_domains','UPDATE,DELETE')
 AND has_table_privilege('portal_runtime','portal_project_handoffs','SELECT')
 AND NOT has_table_privilege('portal_runtime','portal_project_handoffs','INSERT,UPDATE,DELETE')
 AND has_function_privilege('portal_runtime','public.portal_confirm_project_handoff(text,text,text,text,uuid,bigint,bigint,text,text)','EXECUTE')
 AND NOT has_function_privilege('portal_runtime','public.portal_confirm_project_handoff(text,text,text,text,uuid,bigint,bigint,text,text)','EXECUTE WITH GRANT OPTION')
 AND has_table_privilege('portal_runtime','portal_project_feedback','SELECT')
 AND NOT has_table_privilege('portal_runtime','portal_project_feedback','INSERT,UPDATE,DELETE')
 AND has_function_privilege('portal_runtime','public.portal_record_project_feedback(text,text,text,text,uuid,bigint,text,text)','EXECUTE')
 AND NOT has_function_privilege('portal_runtime','public.portal_record_project_feedback(text,text,text,text,uuid,bigint,text,text)','EXECUTE WITH GRANT OPTION')
 AND has_function_privilege('portal_runtime','public.portal_order_work_start(text,text,text,text,text,uuid)','EXECUTE')
 AND NOT has_function_privilege('portal_runtime','public.portal_order_work_start(text,text,text,text,text,uuid)','EXECUTE WITH GRANT OPTION')
 AND has_function_privilege('portal_runtime','public.portal_operator_wait_timing(text,timestamptz,timestamptz,text,text,uuid)','EXECUTE')
 AND NOT has_function_privilege('portal_runtime','public.portal_operator_wait_timing(text,timestamptz,timestamptz,text,text,uuid)','EXECUTE WITH GRANT OPTION')
 AND has_function_privilege('portal_runtime','public.portal_technical_hold_timing(text,timestamptz,timestamptz,text,text,uuid)','EXECUTE')
 AND NOT has_function_privilege('portal_runtime','public.portal_technical_hold_timing(text,timestamptz,timestamptz,text,text,uuid)','EXECUTE WITH GRANT OPTION')
 AND has_function_privilege('portal_runtime','public.portal_technical_hold_request_minutes(text,text,text,text,text,uuid)','EXECUTE')
 AND NOT has_function_privilege('portal_runtime','public.portal_technical_hold_request_minutes(text,text,text,text,text,uuid)','EXECUTE WITH GRANT OPTION')
 AND NOT has_function_privilege('portal_runtime','public.portal_completed_work_holds(text,text,timestamptz,timestamptz,text)','EXECUTE')
 AND has_function_privilege('portal_runtime','public.portal_project_handoff_ready_at(text,text,bigint,text,text,uuid)','EXECUTE')
 AND NOT has_function_privilege('portal_runtime','public.portal_project_handoff_ready_at(text,text,bigint,text,text,uuid)','EXECUTE WITH GRANT OPTION')
 AND NOT has_table_privilege('portal_runtime','portal_work_leases','SELECT')
 AND NOT has_any_column_privilege('portal_runtime','portal_work_pauses','SELECT,INSERT,UPDATE,REFERENCES')
 AND NOT has_table_privilege('portal_runtime','portal_work_pauses','DELETE,TRUNCATE,TRIGGER,MAINTAIN')
 AND has_table_privilege('portal_runtime','portal_agent_mails','SELECT')
 AND has_table_privilege('portal_runtime','portal_agent_mails','INSERT')
 AND has_table_privilege('portal_runtime','portal_agent_mails','UPDATE')
 AND NOT has_table_privilege('portal_runtime','portal_agent_mails','DELETE,TRUNCATE,TRIGGER,REFERENCES,MAINTAIN')
 AND (SELECT bool_and(has_function_privilege('portal_runtime',name,'EXECUTE')
   AND NOT has_function_privilege('portal_runtime',name,'EXECUTE WITH GRANT OPTION'))
   FROM unnest(ARRAY['public.portal_work_pause_state(text,text,text,uuid)','public.portal_customer_work_paused(text,text,text,uuid)',
     'public.portal_set_work_pause(text,text,text,uuid,text,bigint,text,boolean)','public.portal_agent_history(text,text,text,uuid)',
     'public.portal_agent_notices()']) functions(name))
 AND NOT has_any_column_privilege('portal_runtime','portal_preview_receipts','SELECT,INSERT')
 AND has_table_privilege('portal_runtime','portal_hosting_notice_statements','SELECT')
 AND has_table_privilege('portal_runtime','portal_hosting_notice_statements','INSERT')
 AND has_column_privilege('portal_runtime','portal_hosting_notice_statements','state','UPDATE')
 AND NOT has_column_privilege('portal_runtime','portal_hosting_notice_statements','body','UPDATE')
 AND NOT has_table_privilege('portal_runtime','portal_hosting_notice_statements','DELETE')
 AND has_table_privilege('portal_runtime','portal_hosting_notice_follow_ups','SELECT')
 AND has_table_privilege('portal_runtime','portal_hosting_notice_follow_ups','INSERT')
 AND NOT has_table_privilege('portal_runtime','portal_hosting_notice_follow_ups','UPDATE,DELETE')
 AND (SELECT count(*) FROM portal_schema_version)=$1`, migrationFixtureVersionCount).Scan(&exact); err != nil || !exact {
		t.Fatal("repeat migration retained privileges beyond the documented set")
	}
	if err := identity.CheckRuntimeRole(t.Context(), runtime); err != nil {
		t.Fatal("reset web role failed the runtime check")
	}
}
