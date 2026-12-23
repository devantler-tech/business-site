// Package vies asks the European Commission's VIES service whether an EU VAT
// number is valid. An unanswered question is an error, never a negative answer.
// Errors carry VIES's own code, never the number that was asked about.
package vies

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// DefaultBaseURL is the Commission's public service.
const DefaultBaseURL = "https://ec.europa.eu/taxation_customs/vies/rest-api"

var number = regexp.MustCompile(`^[A-Z]{2}[0-9A-Z+*]{2,12}$`)

// ErrUnavailable means VIES or the customer's country gave no answer.
var ErrUnavailable = errors.New("vies: no answer")

// Client asks on behalf of one VAT-registered company, so each valid answer
// carries a reference that documents the check.
type Client struct {
	endpoint, requester string
	http                *http.Client
}

// Result is a definite answer. Name is empty when the country does not share it.
type Result struct {
	Valid           bool
	Name, Reference string
}

// New returns a client that asks for the company with the requester's VAT number.
func New(baseURL, requester string, transport http.RoundTripper) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || !number.MatchString(requester) {
		return nil, errors.New("vies: invalid client configuration")
	}
	return &Client{endpoint: strings.TrimSuffix(u.String(), "/") + "/check-vat-number", requester: requester, http: &http.Client{
		Transport: transport,
		Timeout:   10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}, nil
}

// Check asks about one VAT number with its country prefix.
func (c *Client) Check(ctx context.Context, vat string) (Result, error) {
	if !number.MatchString(vat) {
		return Result{}, nil
	}
	body, err := json.Marshal(map[string]string{
		"countryCode": vat[:2], "vatNumber": vat[2:],
		"requesterMemberStateCode": c.requester[:2], "requesterNumber": c.requester[2:],
	})
	if err != nil {
		return Result{}, ErrUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return Result{}, ErrUnavailable
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return Result{}, ErrUnavailable
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK && res.StatusCode/100 != 4 {
		return Result{}, fmt.Errorf("%w: HTTP %d", ErrUnavailable, res.StatusCode)
	}
	var answer struct {
		Country   string `json:"countryCode"`
		Number    string `json:"vatNumber"`
		Valid     *bool  `json:"valid"`
		Success   *bool  `json:"actionSucceed"`
		Reference string `json:"requestIdentifier"`
		Name      string `json:"name"`
		Errors    []struct {
			Code string `json:"error"`
		} `json:"errorWrappers"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&answer); err != nil {
		return Result{}, ErrUnavailable
	}
	if len(answer.Errors) > 0 {
		// VIES refuses a number that its country could never issue.
		if answer.Errors[0].Code == "INVALID_INPUT" {
			return Result{}, nil
		}
		return Result{}, fmt.Errorf("%w: %.40q", ErrUnavailable, answer.Errors[0].Code)
	}
	if res.StatusCode != http.StatusOK || (answer.Success != nil && !*answer.Success) || answer.Valid == nil || answer.Country+answer.Number != vat {
		return Result{}, ErrUnavailable
	}
	name := strings.TrimSpace(answer.Name)
	if strings.Trim(name, "-") == "" {
		name = ""
	}
	return Result{Valid: *answer.Valid, Name: name, Reference: answer.Reference}, nil
}
