package identity

import (
	"context"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// applicationReading is what the portal found when it last read the application files.
type applicationReading struct {
	mistakes []applicationMistake
	listed   []string // the submission key of each application's request
}

func newApplicationReading(applications []internalApplication, mistakes []applicationMistake) *applicationReading {
	reading := &applicationReading{mistakes: mistakes, listed: make([]string, 0, len(applications))}
	for _, application := range applications {
		reading.listed = append(reading.listed, application.submissionKey("request"))
	}
	return reading
}

// applicationAttention is what the operator has to correct about our own applications.
type applicationAttention struct {
	Mistakes []applicationMistake
	Unlisted []unlistedApplication
	Choices  bool
}

// cspell:words filen læses listen ukendt feltet gyldig linje felt to gange angiv eller vælg kræver
// cspell:words felter samme nøgle flere bruger applikation repositoryet hører ikke
// cspell:words applikationer valg forslag står valget

// Only the reader's fixed messages and a line number belong in a diagnosis.
func (m applicationMistake) DanishProblem() string {
	message := m.Problem
	var location string
	if line, rest, ok := strings.Cut(message, ": "); ok {
		number, err := strconv.Atoi(strings.TrimPrefix(line, "line "))
		if err != nil || number < 1 {
			return ""
		}
		location, message = "Linje "+strconv.Itoa(number)+". ", rest
	}
	reason := map[string]string{
		"the list of repositories can't be read":                  "Listen over repositories kan ikke læses.",
		"a repository isn't one of ours":                          "Repositoryet hører ikke til hos os.",
		"the file can't be read":                                  "Filen kan ikke læses.",
		"the file is not valid YAML":                              "Filen er ikke gyldig YAML.",
		"another repository has an application with the same key": "Flere repositories bruger samme nøgle.",
		"another application in this file has the same key":       "Flere applikationer i filen bruger samme nøgle.",
		"pace is not one that the portal sells":                   "Ukendt valg af Pace.",
		"this field is not known":                                 "Ukendt felt.",
		"this field under suggestions is not known":               "Ukendt felt under suggestions.",
		"suggestions need pace":                                   "Forslag kræver pace.",
		"suggestions must have named fields":                      "Angiv felter under suggestions.",
		"suggestions is there twice":                              "Feltet suggestions står to gange.",
		"enabled is there twice":                                  "Feltet enabled står to gange.",
		"goLive is there twice":                                   "Feltet goLive står to gange.",
		"suggestions must include enabled":                        "Angiv enabled under suggestions.",
		"use true or false for enabled":                           "Vælg true eller false for enabled.",
		"use ask or automatic for goLive":                         "Vælg ask eller automatic for goLive.",
		"automatic needs enabled set to true":                     "Valget automatic kræver enabled sat til true.",
	}[message]
	if reason == "" {
		return ""
	}
	return location + reason
}

// unlistedApplication is registered, but no file names it any more. Its order goes on
// until a person ends it.
type unlistedApplication struct {
	Request, Title string
}

// $1 and $2 are the operator, $3 their membership, $4 the company workspace, $5 how the
// brief of a registered application begins and $6 the applications that a file lists.
const unlistedApplicationRows = `SELECT q.id,` + requestDisplayTitle + `
 FROM portal_requests q` + requestLatestRevision + requestApplicationDetails + ` LEFT JOIN portal_orders o ON (o.request_id,o.client_id)=(q.id,q.client_id)
 WHERE q.client_id=$4 AND starts_with(q.brief,$5) AND q.submission_key<>ALL($6)
 AND NOT ` + projectArchived + `
 AND NOT EXISTS (SELECT 1 FROM portal_request_closures c WHERE (c.request_id,c.client_id)=(q.id,q.client_id))
 AND NOT EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id)
 AND NOT EXISTS (SELECT 1 FROM portal_order_ends e WHERE e.order_id=o.id)
 AND EXISTS (SELECT 1 FROM portal_memberships m WHERE m.issuer=$1 AND m.subject=$2 AND m.role='operator' AND NOT m.revoked AND ($3='' OR m.incarnation::text=$3))
 ORDER BY q.submitted_at,q.id COLLATE "C"`

// readApplicationAttention shows the last reading. Without one there is nothing to say, and
// a reading with a mistake can't tell which applications are missing from the files.
func (s *Foundation) readApplicationAttention(ctx context.Context, p Principal) (applicationAttention, error) {
	reading := s.applicationReading.Load()
	if reading == nil || !s.internalRegistrationReady(ctx) {
		return applicationAttention{}, nil
	}
	if err := s.triageOperator(ctx, p); err != nil {
		return applicationAttention{}, err
	}
	if len(reading.mistakes) > 0 {
		return applicationAttention{Mistakes: reading.mistakes, Choices: s.applicationChoices(ctx)}, nil
	}
	rows, err := s.pool.Query(ctx, unlistedApplicationRows, p.issuer, p.subject, p.membershipIncarnation,
		operatorWorkspace, internalApplicationBrief, reading.listed)
	if err != nil {
		return applicationAttention{}, errTriageStorage
	}
	unlisted, err := pgx.CollectRows(rows, pgx.RowToStructByPos[unlistedApplication])
	if err != nil {
		return applicationAttention{}, errTriageStorage
	}
	return applicationAttention{Unlisted: unlisted}, s.triageOperator(ctx, p)
}
