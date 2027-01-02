package identity

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// errRepositoryRefused is a name we can't use, or the repository of another customer.
var errRepositoryRefused = errors.New("the repository can't belong to this project")

// projectRepositoryName is the rule that portal_work_targets enforces.
var projectRepositoryName = regexp.MustCompile(`^devantler-tech/[a-z0-9][a-z0-9._-]{0,99}$`)

// readProjectRepository gives the newest entry, or nothing before the first.
func readProjectRepository(ctx context.Context, tx pgx.Tx, id, client string) (string, error) {
	var repository string
	if err := tx.QueryRow(ctx, `SELECT coalesce((SELECT repository FROM portal_work_targets WHERE (request_id,client_id)=($1,$2) ORDER BY seq DESC LIMIT 1),'')`, id, client).Scan(&repository); err != nil {
		return "", errTriageStorage
	}
	return repository, nil
}

// parseProjectRepository also reads a pasted address or a name without its owner.
func parseProjectRepository(r *http.Request) (string, bool) {
	if r.ParseForm() != nil {
		return "", false
	}
	for name, values := range r.PostForm {
		if len(values) != 1 || name != "csrf_token" && name != "lang" && name != "repository" {
			return "", false
		}
	}
	name := strings.TrimPrefix(strings.TrimSpace(r.PostForm.Get("repository")), "https://github.com/")
	// The owner goes first, so an address that stops at the owner leaves no name.
	name = strings.TrimPrefix(strings.TrimSuffix(name, "/")+"/", "devantler-tech/")
	return "devantler-tech/" + strings.TrimSuffix(strings.TrimSuffix(name, "/"), ".git"), true
}

// projectRepositoryLock orders two entries of the same repository, which belong to different projects.
const projectRepositoryLock = 1869820538

// recordProjectRepository adds the repository of an ordered project. The newest entry
// applies, so a correction is another entry and the same name again changes nothing.
func (s *Foundation) recordProjectRepository(ctx context.Context, p Principal, id, repository string, check workResponseCheck) error {
	if !projectRepositoryName.MatchString(repository) {
		return errRepositoryRefused
	}
	review, err := s.beginProjectProgress(ctx, p, id)
	if err != nil {
		return err
	}
	defer review.close()
	current, err := readProjectRepository(review.ctx, review.tx, id, review.client)
	if err != nil {
		return err
	}
	// Two operators can give the same repository to two customers at once. The second waits and is refused.
	if _, err := review.tx.Exec(review.ctx, `SELECT pg_advisory_xact_lock($1,hashtext($2))`, projectRepositoryLock, repository); err != nil {
		return errTriageStorage
	}
	var taken bool
	if err := review.tx.QueryRow(review.ctx, `SELECT EXISTS(SELECT 1 FROM portal_work_targets other WHERE other.repository=$2 AND other.client_id<>$1
  AND NOT EXISTS(SELECT 1 FROM portal_work_targets later WHERE (later.request_id,later.client_id)=(other.request_id,other.client_id) AND later.seq>other.seq))`,
		review.client, repository).Scan(&taken); err != nil {
		return errTriageStorage
	}
	if taken {
		return errRepositoryRefused
	}
	ready := s.operatorProjectProgressReady
	if repository != current {
		// Once work stops, a missing repository can still be supplied for collection.
		var missing bool
		if current == "" && s.projectCodeReady(review.ctx) && s.collectionEnabled(review.ctx) {
			_, status, err := readCollection(review.ctx, review.tx, p, review.client, id, true)
			if err != nil {
				return err
			}
			missing = status != nil && status.State == "missing-repository"
		}
		if missing {
			ready = func(ctx context.Context) bool {
				return s.operatorProjectProgressReady(ctx) && s.projectCodeReady(ctx) && s.collectionEnabled(ctx)
			}
		}
		tag, err := review.tx.Exec(review.ctx, `INSERT INTO portal_work_targets(request_id,client_id,repository,operator_issuer,operator_subject)
 SELECT $1,$2,$3,$4,$5 WHERE EXISTS(SELECT 1 FROM portal_orders WHERE (request_id,client_id)=($1,$2))
  AND ($6 OR NOT EXISTS(SELECT 1 FROM portal_request_closures WHERE (request_id,client_id)=($1,$2)))
  AND NOT EXISTS(SELECT 1 FROM portal_workspace_settings WHERE workspace_id=$2 AND closed_at IS NOT NULL)`,
			id, review.client, repository, p.issuer, p.subject, missing)
		if err != nil {
			return errTriageStorage
		}
		if tag.RowsAffected() != 1 {
			return errProposalConflict
		}
	}
	return s.finishWorkResponse(review.ctx, p, review.tx, ready, time.Time{}, review.viewer.Client, check)
}

func (b *browser) submitProjectRepository(w http.ResponseWriter, r *http.Request) {
	runProjectProgressAction(b, w, r, parseProjectRepository, b.foundation.recordProjectRepository)
}
