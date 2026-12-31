package journal

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/devantler-tech/business-site/server/internal/identity"
)

// RecoveryEntry describes a confirmed account removal or an account awaiting resolution.
type RecoveryEntry struct {
	Issuer  string
	Target  identity.CustomerDeletionTarget
	Project identity.ProjectRemoval
	State   State
}

type recoveryPair struct {
	entry             RecoveryEntry
	intent, confirmed bool
}

// ReplayConfirmed applies the original confirmed removals to held restored
// services. A partial, empty, conflicting or unresolved inventory prevents
// replay. The caller supplies a live check for the same restore hold. The
// replay callback must also enforce that hold throughout each removal.
func (j *Journal) ReplayConfirmed(ctx context.Context, issuer, organization string, restoreHeld func() bool,
	replay func(context.Context, string, identity.CustomerDeletionTarget) error) error {
	return j.ReplayRemovals(ctx, issuer, organization, restoreHeld, replay, nil)
}

// ReplayRemovals verifies both kinds of evidence before any callback. Readers
// without project support must keep the restore on hold if a project appears.
func (j *Journal) ReplayRemovals(ctx context.Context, issuer, organization string, restoreHeld func() bool,
	replay func(context.Context, string, identity.CustomerDeletionTarget) error,
	project func(context.Context, identity.ProjectRemoval) error) error {
	if j == nil || issuer == "" || !nativeID.MatchString(organization) || replay == nil ||
		restoreHeld == nil || ctx.Err() != nil || !restoreHeld() {
		return ErrUnconfirmed
	}
	entries, err := j.RecoveryInventory(ctx)
	if err != nil || len(entries) == 0 {
		return ErrUnconfirmed
	}
	seen := make(map[string]bool, len(entries))
	projects := make(map[string]bool)
	for _, entry := range entries {
		if entry.State != Confirmed || entry.Issuer != issuer {
			return ErrUnconfirmed
		}
		if id := entry.Project.Request; id != "" {
			if project == nil || projects[id] {
				return ErrUnconfirmed
			}
			projects[id] = true
			continue
		}
		if entry.Target.Organization != organization || seen[entry.Target.UserID] {
			return ErrUnconfirmed
		}
		seen[entry.Target.UserID] = true
	}
	for _, entry := range entries {
		if ctx.Err() != nil || !restoreHeld() {
			return ErrUnconfirmed
		}
		if entry.Project.Request != "" {
			if project(ctx, entry.Project) != nil {
				return ErrUnconfirmed
			}
		} else if replay(ctx, entry.Issuer, entry.Target) != nil {
			return ErrUnconfirmed
		}
	}
	after, err := j.RecoveryInventory(ctx)
	if err != nil || !slices.Equal(entries, after) || !restoreHeld() || ctx.Err() != nil {
		return ErrUnconfirmed
	}
	return nil
}

// RecoveryInventory reads every scoped page and authenticates each record.
// The restore process holds account mutations and sign-in throughout recovery.
func (j *Journal) RecoveryInventory(ctx context.Context) ([]RecoveryEntry, error) {
	if err := j.verifyRegistration(ctx); err != nil {
		return nil, err
	}
	input := &s3.ListObjectsV2Input{Bucket: aws.String(j.bucket), Prefix: aws.String(j.prefix())}
	pairs := make(map[string]recoveryPair)
	tokens := make(map[string]bool)
	for {
		page, err := j.store.ListObjectsV2(ctx, input)
		if err != nil || page == nil || page.IsTruncated == nil {
			return nil, ErrUnconfirmed
		}
		for _, item := range page.Contents {
			key := aws.ToString(item.Key)
			base, entry, err := j.readEntry(ctx, key)
			if err != nil {
				return nil, err
			}
			pair := pairs[base]
			isIntent := key == base+intent
			if (isIntent && pair.intent) || (!isIntent && pair.confirmed) {
				return nil, ErrUnconfirmed
			}
			pair.entry = entry
			pair.intent = pair.intent || isIntent
			pair.confirmed = pair.confirmed || !isIntent
			pairs[base] = pair
		}
		next := aws.ToString(page.NextContinuationToken)
		if !*page.IsTruncated && next == "" {
			return recoveryEntries(pairs), nil
		}
		if !*page.IsTruncated || next == "" || tokens[next] || len(page.Contents) == 0 {
			return nil, ErrUnconfirmed
		}
		tokens[next] = true
		input.ContinuationToken = page.NextContinuationToken
	}
}

func recoveryEntries(pairs map[string]recoveryPair) []RecoveryEntry {
	entries := make([]RecoveryEntry, 0, len(pairs))
	for _, key := range slices.Sorted(maps.Keys(pairs)) {
		pair := pairs[key]
		// The authenticated confirmation survives expiration of an older intent.
		if pair.confirmed {
			pair.entry.State = Confirmed
		}
		entries = append(entries, pair.entry)
	}
	return entries
}

func (j *Journal) readEntry(ctx context.Context, key string) (string, RecoveryEntry, error) {
	if !strings.HasPrefix(key, j.prefix()) ||
		(!strings.HasSuffix(key, intent) && !strings.HasSuffix(key, confirmed)) ||
		len(key) > len(j.prefix())+64+len(confirmed) {
		return "", RecoveryEntry{}, ErrUnconfirmed
	}
	data, err := j.read(ctx, key)
	var item struct {
		record
		Project identity.ProjectRemoval
	}
	if err != nil || json.Unmarshal(data, &item) != nil {
		return "", RecoveryEntry{}, ErrUnconfirmed
	}
	if item.Project.Request != "" {
		base, expected, err := j.projectBinding(item.Project)
		if err != nil || !bytes.Equal(data, expected) || (key != base+intent && key != base+confirmed) {
			return "", RecoveryEntry{}, ErrUnconfirmed
		}
		return base, RecoveryEntry{Issuer: item.Project.Issuer, Project: item.Project, State: Pending}, nil
	}
	base, expected, err := j.binding(item.Issuer, item.Target)
	if err != nil || !bytes.Equal(data, expected) || (key != base+intent && key != base+confirmed) {
		return "", RecoveryEntry{}, ErrUnconfirmed
	}
	return base, RecoveryEntry{Issuer: item.Issuer, Target: item.Target, State: Pending}, nil
}
