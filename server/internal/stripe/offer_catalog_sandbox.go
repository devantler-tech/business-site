package stripe

// cspell:words livemode

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

const (
	sandboxOfferProductsPath = "/v1/products"
	sandboxOfferMetadataKey  = "portal_sandbox_offer"
	sandboxOfferNeedsCreate  = "create"
)

type sandboxOfferProduct struct {
	offer string
	id    string
	name  string
}

// These fixture IDs also identify the website, app and service entries in the
// one-time checkout verifier's product projection.
var sandboxOfferProducts = [...]sandboxOfferProduct{
	{offer: "website", id: "prod_devantler_test_website", name: "Portal test: Website"},
	{offer: "app", id: "prod_devantler_test_app", name: "Portal test: Web app"},
	{offer: "service", id: "prod_devantler_test_service", name: "Portal test: Integration"},
}

// SandboxOfferProductAction describes a planned or completed catalog operation.
type SandboxOfferProductAction struct {
	Offer  string `json:"offer"`
	ID     string `json:"id"`
	Action string `json:"action"`
}

type sandboxProductResponse struct {
	ID       string            `json:"id"`
	Object   string            `json:"object"`
	Name     string            `json:"name"`
	Active   bool              `json:"active"`
	LiveMode *bool             `json:"livemode"`
	Metadata map[string]string `json:"metadata"`
}

func (p sandboxProductResponse) matches(want sandboxOfferProduct) bool {
	return p.ID == want.id && p.Object == "product" && p.Name == want.name &&
		p.Active && p.LiveMode != nil && !*p.LiveMode &&
		p.Metadata[sandboxOfferMetadataKey] == want.offer
}

// ReconcileSandboxOfferProducts reads all three fixture products before making
// any change. With apply enabled, it creates only missing products.
func (c *Client) ReconcileSandboxOfferProducts(ctx context.Context, apply bool) ([]SandboxOfferProductAction, error) {
	if !c.IsSandbox() {
		return nil, errors.New("stripe: offer catalog requires a sandbox client")
	}

	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	actions := make([]SandboxOfferProductAction, 0, len(sandboxOfferProducts))
	for _, offer := range sandboxOfferProducts {
		action, err := c.planSandboxOfferProduct(ctx, offer)
		if err != nil {
			return nil, err
		}
		actions = append(actions, SandboxOfferProductAction{Offer: offer.offer, ID: offer.id, Action: action})
	}
	if !apply {
		return actions, nil
	}

	for i, offer := range sandboxOfferProducts {
		if actions[i].Action == sandboxOfferNeedsCreate {
			if err := c.createSandboxOfferProduct(ctx, offer); err != nil {
				return nil, err
			}
			actions[i].Action = "created"
		}
	}
	return actions, nil
}

func (c *Client) planSandboxOfferProduct(ctx context.Context, offer sandboxOfferProduct) (string, error) {
	var product sandboxProductResponse
	err := c.call(ctx, http.MethodGet, sandboxOfferProductsPath+"/"+offer.id, nil, "", &product)
	var failure *Error
	switch {
	case errors.As(err, &failure) && failure.Status == http.StatusNotFound && failure.Code == "resource_missing":
		return sandboxOfferNeedsCreate, nil
	case err != nil:
		return "", fmt.Errorf("stripe: could not read the %s test product", offer.offer)
	case !product.matches(offer):
		return "", fmt.Errorf("stripe: the %s test product conflicts with the catalog", offer.offer)
	default:
		return "reuse", nil
	}
}

func (c *Client) createSandboxOfferProduct(ctx context.Context, offer sandboxOfferProduct) error {
	form := url.Values{
		"id":     {offer.id},
		"name":   {offer.name},
		"active": {"true"},
		"metadata[" + sandboxOfferMetadataKey + "]": {offer.offer},
	}
	var product sandboxProductResponse
	key := "portal-sandbox-offer-catalog-v1-" + offer.offer
	if err := c.call(ctx, http.MethodPost, sandboxOfferProductsPath, form, key, &product); err != nil {
		return fmt.Errorf("stripe: could not create the %s test product", offer.offer)
	}
	if !product.matches(offer) {
		return fmt.Errorf("stripe: the %s test product returned by create conflicts with the catalog", offer.offer)
	}
	action, err := c.planSandboxOfferProduct(ctx, offer)
	if err != nil || action == sandboxOfferNeedsCreate {
		return fmt.Errorf("stripe: could not read back the %s test product", offer.offer)
	}
	return nil
}
