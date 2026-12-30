package identity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/workerapi"
	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

const workerMaterialsPath = "/work/v1/materials"

// workerMaterialsFixture has one eligible website order, whose customer sent texts, a
// logo and two photos, and an order of another customer with a photo of its own.
func workerMaterialsFixture(t *testing.T) (q *queueFixture, token string, sent workerapi.Materials, foreign string) {
	t.Helper()
	q = workerQueueFixture(t)
	setWorkerMaterialsFlags(t, q, true)
	worker := newWorkerPolicyFixture(t, "first", workerClaimAction, workerReleaseAction, workerMaterialsAction, workerPictureAction)
	if err := q.svc.LinkWorkers(worker.policy(t)); err != nil {
		t.Fatal(err)
	}
	fixtureExec(t, q.owner, `UPDATE portal_requests SET product='website' WHERE id=$1`, proposalRequestID)
	other := secret()
	q.project(t, other, "client-of-another-site", time.Date(2026, 1, 5, 3, 4, 5, 0, time.UTC))
	sent = workerapi.Materials{Business: "A fictional bakery.", Services: "Bread", Contact: "Main Street 1", Other: "Warm tones", Complete: true,
		Pictures: []workerapi.MaterialPicture{{Picture: websiteLogoPicture}, {Picture: secret(), Description: "The shop"}, {Picture: secret(), Description: "The oven"}}}
	foreign = secret()
	for request, photos := range map[string][]workerapi.MaterialPicture{proposalRequestID: sent.Pictures[1:], other: {{Picture: foreign, Description: "Somebody else's garden"}}} {
		fixtureExec(t, q.owner, `INSERT INTO portal_website_materials(order_id,revision,business,services,contact,other,logo)
 SELECT id,$2,$3,$4,$5,$6,'logo-bytes' FROM portal_orders WHERE request_id=$1`, request, secret(), sent.Business, sent.Services, sent.Contact, sent.Other)
		fixtureExec(t, q.owner, `INSERT INTO portal_website_materials_completions(order_id) SELECT id FROM portal_orders WHERE request_id=$1`, request)
		for _, photo := range photos {
			fixtureExec(t, q.owner, `INSERT INTO portal_website_photos(id,order_id,photo,description)
 SELECT $2,id,convert_to('photo '||$2,'UTF8'),$3 FROM portal_orders WHERE request_id=$1`, request, photo.Picture, photo.Description)
		}
	}
	return q, worker.token(t, nil), sent, foreign
}

func setWorkerMaterialsFlags(t *testing.T, q *queueFixture, on bool) {
	t.Helper()
	flags := queueFlags()
	flags["portal-website-materials"] = memprovider.InMemoryFlag{Key: "portal-website-materials", State: memprovider.Enabled, DefaultVariant: "value", Variants: map[string]any{"value": on}}
	setEligibilityFlags(t, q.browserFixture, flags)
}

func claimWorkerMaterials(t *testing.T, q *queueFixture, token string) workerLeaseView {
	t.Helper()
	var lease workerLeaseView
	claim := workerFixtureJSON(t, map[string]string{"key": secret()})
	if err := json.Unmarshal([]byte(workerHTTPRequest(t, q, "POST", "/work/v1/claim", token, claim, "", http.StatusOK)), &lease); err != nil || lease.Item != proposalRequestID {
		t.Fatalf("the worker holds %q, want the fixture order (%v)", lease.Item, err)
	}
	return lease
}

func TestOperatorWorkerReadsTheMaterialsOfItsOwnOrder(t *testing.T) {
	q, token, sent, foreign := workerMaterialsFixture(t)
	lost := `{"error":"lost"}`
	for _, path := range []string{workerMaterialsPath, workerMaterialsPath + "/logo"} {
		if got := workerHTTPRequest(t, q, "GET", path, token, "", "", http.StatusConflict); got != lost {
			t.Fatalf("%s answered without an open window: %s", path, got)
		}
	}
	lease := claimWorkerMaterials(t, q, token)

	var got workerapi.Materials
	if err := json.Unmarshal([]byte(workerHTTPRequest(t, q, "GET", workerMaterialsPath, token, "", "", http.StatusOK)), &got); err != nil || !reflect.DeepEqual(got, sent) {
		t.Fatalf("the worker read %+v, want %+v (%v)", got, sent, err)
	}
	for picture, want := range map[string]workerapi.PictureFile{
		websiteLogoPicture:       {Type: "image/png", Data: []byte("logo-bytes")},
		sent.Pictures[2].Picture: {Type: "image/jpeg", Data: []byte("photo " + sent.Pictures[2].Picture)},
	} {
		var file workerapi.PictureFile
		if err := json.Unmarshal([]byte(workerHTTPRequest(t, q, "GET", workerMaterialsPath+"/"+picture, token, "", "", http.StatusOK)), &file); err != nil ||
			file.Type != want.Type || !bytes.Equal(file.Data, want.Data) {
			t.Fatalf("picture %q is %+v, want %+v (%v)", picture, file, want, err)
		}
	}
	// Another customer's photo looks like one that does not exist.
	for _, picture := range []string{foreign, secret()} {
		if got := workerHTTPRequest(t, q, "GET", workerMaterialsPath+"/"+picture, token, "", "", http.StatusOK); got != "null" {
			t.Fatalf("a picture outside the order was answered: %s", got)
		}
	}
	workerHTTPRequest(t, q, "GET", workerMaterialsPath+"/other", token, "", "", http.StatusBadRequest)
	workerHTTPRequest(t, q, "GET", workerMaterialsPath+"?order="+foreign, token, "", "", http.StatusBadRequest)

	rows, err := q.owner.Query(t.Context(), `SELECT DISTINCT action||' '||target FROM portal_operator_audit
 WHERE action LIKE 'work.materials%' AND outcome='allowed' AND actor_kind='agent'`)
	if err != nil {
		t.Fatal(err)
	}
	reads, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	recorded := map[string]bool{}
	for _, read := range reads {
		recorded[read] = true
	}
	for _, want := range []string{"work.materials " + proposalRequestID, "work.materials.picture " + proposalRequestID + "/logo",
		"work.materials.picture " + proposalRequestID + "/" + sent.Pictures[2].Picture} {
		if !recorded[want] {
			t.Errorf("the audit log has no %q", want)
		}
	}
	restore := pauseOperatorAudit(t)
	workerHTTPRequest(t, q, "GET", workerMaterialsPath, token, "", "", http.StatusServiceUnavailable)
	restore()

	release := workerFixtureJSON(t, map[string]any{"fence": lease.Fence, "event": lease.Event, "key": secret(), "outcome": "paused", "note": "Saved progress"})
	workerHTTPRequest(t, q, "POST", "/work/v1/release", token, release, "", http.StatusOK)
	if got := workerHTTPRequest(t, q, "GET", workerMaterialsPath, token, "", "", http.StatusConflict); got != lost {
		t.Fatalf("the materials stayed open after the release: %s", got)
	}
}

func TestOperatorWorkerMaterialsNeedTheirSwitchAndGrants(t *testing.T) {
	q, token, _, _ := workerMaterialsFixture(t)
	claimWorkerMaterials(t, q, token)
	reads := []string{workerMaterialsPath, workerMaterialsPath + "/logo"}
	setWorkerMaterialsFlags(t, q, false)
	for _, path := range reads {
		workerHTTPRequest(t, q, "GET", path, token, "", "", http.StatusServiceUnavailable)
	}
	setWorkerMaterialsFlags(t, q, true)

	// The switch alone opens nothing: only a website order has materials.
	fixtureExec(t, q.owner, `UPDATE portal_requests SET product='app' WHERE id=$1`, proposalRequestID)
	for _, path := range reads {
		if got := workerHTTPRequest(t, q, "GET", path, token, "", "", http.StatusOK); got != "null" {
			t.Fatalf("%s answered for an order without website materials: %s", path, got)
		}
	}
}

func TestOperatorWorkerMaterialsRequireTheirOwnGrant(t *testing.T) {
	q := workerQueueFixture(t)
	setWorkerMaterialsFlags(t, q, true)
	worker := newWorkerPolicyFixture(t, "without-materials", workerClaimAction, workerCurrentAction, workerRenewAction, workerReleaseAction)
	if err := q.svc.LinkWorkers(worker.policy(t)); err != nil {
		t.Fatal(err)
	}
	token := worker.token(t, nil)
	claimWorkerMaterials(t, q, token)
	workerHTTPRequest(t, q, "GET", workerMaterialsPath, token, "", "", http.StatusForbidden)
	workerHTTPRequest(t, q, "GET", workerMaterialsPath+"/logo", token, "", "", http.StatusForbidden)
}

func TestOperatorWorkerOnAFixReadsNoMaterials(t *testing.T) {
	q, _, fix := newFixQueueFixture(t)
	q.claims(t, proposalRequestID, fix)
	err := q.svc.heldMaterials(t.Context(), q.worker, admitted, func(context.Context, pgx.Tx, *workLease) error {
		t.Error("a fix opened the materials of the order")
		return nil
	})
	if !errors.Is(err, workLost) {
		t.Fatalf("a worker on a fix got %v", err)
	}
}

// A released window stops an answer that still waits for its audit record.
func TestOperatorWorkerMaterialsStopWithTheirWindow(t *testing.T) {
	q, token, _, _ := workerMaterialsFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	for _, path := range []string{workerMaterialsPath, workerMaterialsPath + "/logo"} {
		lease := claimWorkerMaterials(t, q, token)
		holder := beginFixtureTransaction(ctx, t, q.owner)
		fixtureExec(t, holder, `LOCK TABLE portal_operator_audit IN SHARE MODE`)
		answered := make(chan int, 1)
		go func() {
			answered <- workerStatus(ctx, q, path, token)
		}()
		q.waiting(ctx, t, 1)
		fixtureExec(t, q.owner, `UPDATE portal_work_leases SET released_at=clock_timestamp() WHERE fence=$1`, lease.Fence)
		if err := holder.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if status := <-answered; status != http.StatusServiceUnavailable {
			t.Fatalf("%s answered %d after its window was given back", path, status)
		}
	}
}

// workerStatus reads one path away from the test's own goroutine.
func workerStatus(ctx context.Context, q *queueFixture, path, token string) int {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, q.site.URL+operatorAPIRoot+path, http.NoBody)
	if err != nil {
		return 0
	}
	r.Header.Set("Authorization", "Bearer "+token)
	res, err := q.site.Client().Do(r)
	if err != nil {
		return 0
	}
	if err := res.Body.Close(); err != nil {
		return 0
	}
	return res.StatusCode
}
