// Package repository handles GitHub access for connected customer repositories.
package repository

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
)

// maxInstallationWebhookBytes matches GitHub's 25 MB delivery limit.
const maxInstallationWebhookBytes = 25_000_000

var (
	webhookDeliveryID   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	errWebhookSignature = errors.New("invalid GitHub webhook signature")
	errWebhookHeaders   = errors.New("invalid GitHub webhook headers")
	errWebhookRead      = errors.New("could not read GitHub webhook body")
	errWebhookSize      = errors.New("GitHub webhook body exceeds the delivery limit")
	errWebhookPayload   = errors.New("invalid GitHub webhook payload")
)

// Access identifies bindings by their stable GitHub IDs. A nonzero
// installation or previous owner restricts which bindings are revoked.
type Access struct {
	InstallationID  int64
	RepositoryID    int64
	PreviousOwnerID int64
}

// InstallationWebhook carries an authenticated delivery's access effects.
// A recheck requests a new GitHub read. It conveys no grant of access.
// The receiver must deduplicate DeliveryID when applying an effect.
type InstallationWebhook struct {
	DeliveryID            string
	RevokedInstallationID int64
	RevokedRepositories   []Access
	RecheckInstallationID int64
}

type webhookIdentity struct {
	ID int64 `json:"id"`
}

type webhookInstallationPayload struct {
	Action              string                    `json:"action"`
	Installation        webhookIdentity           `json:"installation"`
	Repository          *webhookIdentity          `json:"repository"`
	RepositoriesAdded   []webhookIdentity         `json:"repositories_added"`
	RepositoriesRemoved []webhookIdentity         `json:"repositories_removed"`
	Changes             *webhookRepositoryChanges `json:"changes"`
}

type webhookRepositoryChanges struct {
	Owner struct {
		From struct {
			User *webhookIdentity `json:"user"`
		} `json:"from"`
	} `json:"owner"`
}

// ReadInstallationWebhook verifies the SHA-256 HMAC over the exact request
// bytes before decoding any JSON. It expects GitHub's JSON delivery format.
// Use a webhook secret dedicated to the customer App's installation and
// repository events. GitHub's signature covers the body, while the event and
// delivery headers supply routing and deduplication metadata.
func ReadInstallationWebhook(body io.Reader, headers http.Header, secret []byte) (InstallationWebhook, error) {
	signature := headers.Values("X-Hub-Signature-256")
	if len(secret) == 0 || len(signature) != 1 {
		return InstallationWebhook{}, errWebhookSignature
	}
	digest, ok := strings.CutPrefix(signature[0], "sha256=")
	if !ok || len(digest) != 2*sha256.Size {
		return InstallationWebhook{}, errWebhookSignature
	}
	provided, err := hex.DecodeString(digest)
	if err != nil {
		return InstallationWebhook{}, errWebhookSignature
	}

	if body == nil {
		return InstallationWebhook{}, errWebhookRead
	}
	data, err := io.ReadAll(io.LimitReader(body, maxInstallationWebhookBytes+1))
	if err != nil {
		return InstallationWebhook{}, errWebhookRead
	}
	if len(data) > maxInstallationWebhookBytes {
		return InstallationWebhook{}, errWebhookSize
	}
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write(data)
	if !hmac.Equal(provided, mac.Sum(nil)) {
		return InstallationWebhook{}, errWebhookSignature
	}

	ids := headers.Values("X-GitHub-Delivery")
	events := headers.Values("X-GitHub-Event")
	if len(ids) != 1 || !webhookDeliveryID.MatchString(ids[0]) || len(events) != 1 || events[0] == "" {
		return InstallationWebhook{}, errWebhookHeaders
	}
	result := InstallationWebhook{DeliveryID: strings.ToLower(ids[0])}
	switch events[0] {
	case "installation", "installation_repositories", "repository":
		var payload webhookInstallationPayload
		if err := json.Unmarshal(data, &payload); err != nil || payload.Action == "" {
			return InstallationWebhook{}, errWebhookPayload
		}
		if err := payload.apply(events[0], &result); err != nil {
			return InstallationWebhook{}, err
		}
	}
	return result, nil
}

func (payload webhookInstallationPayload) apply(event string, result *InstallationWebhook) error {
	installationID := payload.Installation.ID
	switch event + "." + payload.Action {
	case "installation.suspend", "installation.deleted":
		if installationID <= 0 || payload.Repository != nil {
			return errWebhookPayload
		}
		result.RevokedInstallationID = installationID
	case "installation.created", "installation.unsuspend":
		if installationID <= 0 || payload.Repository != nil {
			return errWebhookPayload
		}
		result.RecheckInstallationID = installationID
	case "installation_repositories.added":
		if installationID <= 0 || payload.RepositoriesAdded == nil {
			return errWebhookPayload
		}
		result.RecheckInstallationID = installationID
	case "installation_repositories.removed":
		if installationID <= 0 || payload.RepositoriesRemoved == nil {
			return errWebhookPayload
		}
		if len(payload.RepositoriesRemoved) == 0 {
			// GitHub can omit the list of removed repositories when a customer
			// narrows selection. Block the installation until a live recheck.
			result.RevokedInstallationID = installationID
			result.RecheckInstallationID = installationID
			return nil
		}
		seen := make(map[int64]bool, len(payload.RepositoriesRemoved))
		for _, repository := range payload.RepositoriesRemoved {
			if repository.ID <= 0 {
				return errWebhookPayload
			}
			if !seen[repository.ID] {
				seen[repository.ID] = true
				result.RevokedRepositories = append(result.RevokedRepositories,
					Access{InstallationID: installationID, RepositoryID: repository.ID})
			}
		}
	case "repository.deleted", "repository.transferred":
		if payload.Repository == nil || payload.Repository.ID <= 0 {
			return errWebhookPayload
		}
		revocation := Access{RepositoryID: payload.Repository.ID}
		if payload.Action == "transferred" {
			if payload.Changes == nil {
				return errWebhookPayload
			}
			if previous := payload.Changes.Owner.From.User; previous != nil {
				if previous.ID <= 0 {
					return errWebhookPayload
				}
				revocation.PreviousOwnerID = previous.ID
			}
		}
		result.RevokedRepositories = []Access{revocation}
	}
	return nil
}
