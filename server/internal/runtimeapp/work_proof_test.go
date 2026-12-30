package runtimeapp

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestWorkerProofKeyCannotAlsoBeAWorkerKey(t *testing.T) {
	public := func() ed25519.PublicKey {
		key, _, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	worker := public()
	der, err := x509.MarshalPKIXPublicKey(worker)
	if err != nil {
		t.Fatal(err)
	}
	key := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	raw := fmt.Sprintf(`[{"issuer":"https://worker.example.invalid","subject":"fictional","audience":"queue","public_key":%q,"grants":["work.release"]}]`, key)
	pinned := hex.EncodeToString(public())
	for _, tc := range []struct {
		policy, proof, profile string
		want                   bool
	}{
		{raw, "", "production", true},
		{raw, pinned, "production", true},
		{raw, hex.EncodeToString(worker), "production", false},
		{raw, strings.Repeat("0", 64), "production", false},
		{raw, "invalid", "production", false},
		{raw, pinned, "", false},
		{"", pinned, "production", false},
		{"[]", pinned, "production", false},
	} {
		c, err := ReadConfig(settingsEnv(withPortal(map[string]string{
			"PORTAL_IDENTITY_PROFILE": tc.profile,
			"PORTAL_WORKER_SUBJECTS":  tc.policy,
			"PORTAL_WORK_PROOF_KEY":   tc.proof,
		})))
		if tc.want && (err != nil || c.workProofKey != tc.proof) || !tc.want && !errors.Is(err, ErrConfig) {
			t.Fatalf("worker policy and delivery key admission, expected %t", tc.want)
		}
	}
	requireProjected(t, "PORTAL_WORK_PROOF_KEY")
}
