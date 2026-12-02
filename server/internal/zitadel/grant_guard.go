package zitadel

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// GrantGuard is a synchronous ZITADEL request action for the customer's
// organization. It uses a separately provisioned, instance-wide read-only client.
type GrantGuard struct {
	reader     *Client
	instanceID string
	key        string
}

// NewGrantGuard installs no actions and reads no credentials. Configure the
// provider with exact request executions and interrupt-on-error before enabling deletion.
func NewGrantGuard(reader *Client, instanceID, key string) (*GrantGuard, error) {
	if reader == nil || !identifier.MatchString(reader.org) || !identifier.MatchString(instanceID) ||
		len(key) < 16 || len(key) > 1024 || strings.ContainsAny(key, " \t\r\n\x00") {
		return nil, ErrUnavailable
	}
	return &GrantGuard{reader: reader, instanceID: instanceID, key: key}, nil
}

const (
	guardSignatureHeader = "Zitadel-Signature"
	guardRequestLimit    = 64 << 10
	guardTimeTolerance   = 30 * time.Second
	guardLookupTimeout   = 4 * time.Second
	managementService    = "/zitadel.management.v1.ManagementService/"
	adminService         = "/zitadel.admin.v1.AdminService/"
	permissionService    = "/zitadel.internal_permission.v2.InternalPermissionService/"
	permissionBeta       = "/zitadel.internal_permission.v2beta.InternalPermissionService/"
	authorizationService = "/zitadel.authorization.v2.AuthorizationService/"
	authorizationBeta    = "/zitadel.authorization.v2beta.AuthorizationService/"
	userService          = "/zitadel.user.v2.UserService/"
	userServiceBeta      = "/zitadel.user.v2beta.UserService/"
	schemaUserService    = "/zitadel.resources.user.v3alpha.ZITADELUsers/"
)

type grantInvocation struct {
	InstanceID string          `json:"instanceID"`
	Actor      string          `json:"userID"`
	OrgID      string          `json:"orgID"`
	Method     string          `json:"fullMethod"`
	Request    *grantRequest   `json:"request"`
	Response   json.RawMessage `json:"response"`
}

type grantRequest struct {
	UserID  string `json:"userId"`
	GrantID string `json:"grantId"`
	ID      string `json:"id"`
	Admins  []struct {
		UserID string    `json:"userId"`
		Human  *struct{} `json:"human"`
	} `json:"admins"`
	OrganizationID string `json:"organizationId"`
	Organization   struct {
		ID string `json:"orgId"`
	} `json:"organization"`
	User *struct {
		ID string `json:"userId"`
	} `json:"user"`
}

type identityRule uint8

const (
	directRecipient identityRule = iota + 1
	authorizationRecipient
	legacyAuthorizationRecipient
	organizationCreator
	organizationAdministrators
	contextAccountCreation
	organizationAccountCreation
	schemaAccountCreation
	bulkImport
)

// Every entry requires its own synchronous native request execution.
var guardedIdentityMethods = map[string]identityRule{
	managementService + "AddOrgMember":                           directRecipient,
	managementService + "UpdateOrgMember":                        directRecipient,
	managementService + "AddProjectMember":                       directRecipient,
	managementService + "UpdateProjectMember":                    directRecipient,
	managementService + "AddProjectGrantMember":                  directRecipient,
	managementService + "UpdateProjectGrantMember":               directRecipient,
	managementService + "AddUserGrant":                           directRecipient,
	adminService + "AddIAMMember":                                directRecipient,
	adminService + "UpdateIAMMember":                             directRecipient,
	permissionService + "CreateAdministrator":                    directRecipient,
	permissionService + "UpdateAdministrator":                    directRecipient,
	permissionBeta + "CreateAdministrator":                       directRecipient,
	permissionBeta + "UpdateAdministrator":                       directRecipient,
	authorizationService + "CreateAuthorization":                 directRecipient,
	authorizationBeta + "CreateAuthorization":                    directRecipient,
	authorizationService + "UpdateAuthorization":                 authorizationRecipient,
	authorizationService + "ActivateAuthorization":               authorizationRecipient,
	authorizationBeta + "UpdateAuthorization":                    authorizationRecipient,
	authorizationBeta + "ActivateAuthorization":                  authorizationRecipient,
	managementService + "UpdateUserGrant":                        legacyAuthorizationRecipient,
	managementService + "ReactivateUserGrant":                    legacyAuthorizationRecipient,
	managementService + "AddOrg":                                 organizationCreator,
	managementService + "AddMachineUser":                         contextAccountCreation,
	"/zitadel.org.v2.OrganizationService/AddOrganization":        organizationAdministrators,
	"/zitadel.org.v2beta.OrganizationService/CreateOrganization": organizationAdministrators,
	userService + "AddHumanUser":                                 contextAccountCreation,
	userServiceBeta + "AddHumanUser":                             contextAccountCreation,
	userService + "CreateUser":                                   organizationAccountCreation,
	schemaUserService + "CreateUser":                             schemaAccountCreation,
	adminService + "ImportData":                                  bulkImport,
}

func (g *GrantGuard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, guardRequestLimit))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil || !g.authentic(time.Now(), raw, r.Header.Values(guardSignatureHeader)) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var invocation grantInvocation
	ctx, cancel := context.WithTimeout(r.Context(), guardLookupTimeout)
	defer cancel()
	if json.Unmarshal(raw, &invocation) != nil || invocation.InstanceID != g.instanceID ||
		!identifier.MatchString(invocation.Actor) || invocation.Request == nil || invocation.Response != nil ||
		!g.allow(ctx, invocation) || ctx.Err() != nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (g *GrantGuard) authentic(now time.Time, payload []byte, headers []string) bool {
	if len(headers) != 1 || len(headers[0]) > 512 {
		return false
	}
	stamp, parts, ok := strings.Cut(headers[0], ",")
	seconds, found := strings.CutPrefix(stamp, "t=")
	epoch, err := strconv.ParseInt(seconds, 10, 64)
	if !ok || !found || err != nil || strconv.FormatInt(epoch, 10) != seconds ||
		now.Sub(time.Unix(epoch, 0)).Abs() > guardTimeTolerance {
		return false
	}
	mac := hmac.New(sha256.New, []byte(g.key))
	_, _ = io.WriteString(mac, seconds+".")
	_, _ = mac.Write(payload)
	expected := mac.Sum(nil)
	valid := false
	for part := range strings.SplitSeq(parts, ",") {
		digest, ok := strings.CutPrefix(part, "v1=")
		if !ok {
			return false
		}
		candidate, err := hex.DecodeString(digest)
		if err != nil || len(candidate) != sha256.Size {
			return false
		}
		valid = hmac.Equal(candidate, expected) || valid
	}
	return valid
}

func (g *GrantGuard) allow(ctx context.Context, call grantInvocation) bool {
	req := call.Request
	switch guardedIdentityMethods[call.Method] {
	case directRecipient:
		return g.outsideCustomerHumans(ctx, req.UserID)
	case authorizationRecipient:
		return g.outsideCustomerHumans(ctx, g.authorizationRecipient(ctx, req.ID))
	case legacyAuthorizationRecipient:
		recipient := g.authorizationRecipient(ctx, req.GrantID)
		return recipient == req.UserID && g.outsideCustomerHumans(ctx, recipient)
	case organizationCreator:
		// Legacy organization creation assigns ownership to the signed caller.
		return g.outsideCustomerHumans(ctx, call.Actor)
	case organizationAdministrators:
		return g.organizationAdminsAllowed(ctx, req)
	case contextAccountCreation:
		return g.accountCreationAllowed(req.UserID, call.OrgID)
	case organizationAccountCreation:
		return g.accountCreationAllowed(req.UserID, req.OrganizationID)
	case schemaAccountCreation:
		org := req.Organization.ID
		if org == "" {
			org = call.OrgID
		}
		return req.User != nil && g.accountCreationAllowed(req.User.ID, org)
	default:
		// Bulk imports cannot prove the identity of every recipient.
		return false
	}
}

func (g *GrantGuard) accountCreationAllowed(id, org string) bool {
	// An explicitly selected ID is allowed only for a known, unrelated organization.
	return id == "" || (identifier.MatchString(org) && org != g.reader.org)
}

func (g *GrantGuard) organizationAdminsAllowed(ctx context.Context, req *grantRequest) bool {
	for _, admin := range req.Admins {
		// A new inline human is created with the new organization. Only
		// the userId variant can add an owner from an existing organization.
		if admin.Human != nil && admin.UserID == "" {
			continue
		}
		if admin.Human != nil || !g.outsideCustomerHumans(ctx, admin.UserID) {
			return false
		}
	}
	return true
}

func (g *GrantGuard) outsideCustomerHumans(ctx context.Context, id string) bool {
	account, err := g.reader.readUser(ctx, id)
	return err == nil && identifier.MatchString(account.Details.Owner) && (account.Human == nil) != (account.Machine == nil) &&
		(account.Details.Owner != g.reader.org || account.Machine != nil)
}

func (g *GrantGuard) authorizationRecipient(ctx context.Context, id string) string {
	if !identifier.MatchString(id) {
		return ""
	}
	query := map[string]any{
		"pagination": map[string]string{"limit": "2"},
		"filters": []any{map[string]any{
			"authorizationIds": map[string][]string{"ids": {id}},
		}},
	}
	var result struct {
		Pagination struct {
			Total uint64 `json:"totalResult,string"`
		} `json:"pagination"`
		Authorizations []struct {
			ID   string `json:"id"`
			User struct {
				ID string `json:"id"`
			} `json:"user"`
		} `json:"authorizations"`
	}
	if _, err := g.reader.call(ctx, http.MethodPost, authorizationService+"ListAuthorizations", query, &result, nil); err != nil ||
		result.Pagination.Total != 1 || len(result.Authorizations) != 1 || result.Authorizations[0].ID != id {
		return ""
	}
	return result.Authorizations[0].User.ID
}
