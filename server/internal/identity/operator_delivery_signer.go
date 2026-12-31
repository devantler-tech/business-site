package identity

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const deliveryRecordPath = workerAPIRoot + "/delivery-record"

type deliveryRecordPosition struct {
	worker, item       string
	fence, event, pull int64
}

func readDeliveryRecordPosition(r *http.Request) (deliveryRecordPosition, error) {
	raw := r.URL.RawQuery
	if r.ContentLength != 0 || len(raw) > 512 || strings.Count(raw, "&") != 4 {
		return deliveryRecordPosition{}, errOperatorInput
	}
	query, err := url.ParseQuery(raw)
	if err != nil || len(query) != 5 {
		return deliveryRecordPosition{}, errOperatorInput
	}
	for _, field := range []string{"worker", "item", "fence", "event", "pull"} {
		if len(query[field]) != 1 {
			return deliveryRecordPosition{}, errOperatorInput
		}
	}
	worker, item := query.Get("worker"), query.Get("item")
	fence, fenceOK := deliveryRecordNumber(query.Get("fence"))
	event, eventOK := deliveryRecordNumber(query.Get("event"))
	rawPull := query.Get("pull")
	pull, pullOK := deliveryRecordNumber(rawPull)
	if !validWorkDigest(worker) || !opaqueRequestID.MatchString(item) || !fenceOK || fence == 0 ||
		!eventOK || !pullOK || !workPullNumber.MatchString(rawPull) {
		return deliveryRecordPosition{}, errOperatorInput
	}
	return deliveryRecordPosition{worker: worker, item: item, fence: fence, event: event, pull: pull}, nil
}

func deliveryRecordNumber(raw string) (int64, bool) {
	value, err := strconv.ParseInt(raw, 10, 64)
	return value, err == nil && value >= 0 && strconv.FormatInt(value, 10) == raw
}

func (b *browser) readForDeliverySigner(ctx context.Context, r *http.Request) (any, error) {
	signer, check, err := b.workerCall(ctx, deliveryRecordReadAction)
	if err != nil {
		return nil, err
	}
	position, err := readDeliveryRecordPosition(r)
	if err != nil {
		return nil, err
	}
	record, err := b.foundation.approvedDeliveryRecord(ctx, signer, position.worker, position.item, position.fence, position.event, position.pull, check)
	if err != nil {
		return nil, err
	}
	if record == nil {
		return nil, workLost
	}
	// The audit insert can wait after the read transaction. Recheck the
	// exact position before answering with the completed record.
	bound, _ := ctx.Value(operatorAuthorityKey{}).(*operatorAuthority)
	current := bound.current
	bound.current = func(ctx context.Context, query privateResponseQuery) bool {
		if !current(ctx, query) || (len(record.Lease.CustomerAnswers) > 0 && !b.foundation.questionsReady(ctx)) {
			return false
		}
		held, err := readWorkLease(ctx, query, position.worker)
		return err == nil && held != nil && held.Fence == position.fence && held.Event == position.event &&
			workerLeaseResponse(held).Item == position.item && ctx.Err() == nil && time.Now().Before(held.Expires) &&
			b.foundation.workClassReady(ctx, held.Class) && (!held.Reviewed || b.foundation.workReviewReady(ctx)) &&
			(held.DeliveryProblem == nil || b.foundation.deliveryReady(ctx))
	}
	setOperatorTarget(ctx, record.Lease.Item)
	return record, nil
}
