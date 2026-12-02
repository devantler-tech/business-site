package runtimeapp

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/devantler-tech/business-site/server/internal/zitadel"
)

// ErrCustomerGrantGuard omits private inputs and provider diagnostics.
var ErrCustomerGrantGuard = errors.New("customer identity grant guard is unavailable")

// CustomerGrantGuard loads only the dedicated guard projection and serves no
// site, portal, database, or operator endpoints.
func CustomerGrantGuard(filename string) (http.Handler, error) {
	if !filepath.IsAbs(filename) || os.Geteuid() <= 0 || os.Getegid() <= 0 {
		return nil, ErrCustomerGrantGuard
	}
	data, err := projectionBytes(filename)
	if err != nil {
		return nil, ErrCustomerGrantGuard
	}
	var config struct {
		Issuer               string `json:"issuer"`
		CustomerOrganization string `json:"customerOrganization"`
		Instance             string `json:"instance"`
		SigningKey           string `json:"signingKey"`
		ReaderToken          string `json:"readerToken"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&config) != nil || decoder.Decode(new(json.RawMessage)) != io.EOF ||
		config.ReaderToken == "" || strings.ContainsAny(config.ReaderToken, " \t\r\n\x00") {
		return nil, ErrCustomerGrantGuard
	}
	reader, err := zitadel.New(config.Issuer, config.CustomerOrganization, func() (string, error) {
		return config.ReaderToken, nil
	}, &http.Client{Transport: &http.Transport{ForceAttemptHTTP2: true}})
	if err != nil {
		return nil, ErrCustomerGrantGuard
	}
	guard, err := zitadel.NewGrantGuard(reader, config.Instance, config.SigningKey)
	if err != nil {
		return nil, ErrCustomerGrantGuard
	}
	mux := http.NewServeMux()
	mux.Handle("/check", guard)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	return mux, nil
}
