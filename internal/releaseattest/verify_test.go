package releaseattest

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/sigstore/sigstore-go/pkg/root"
)

func TestVerifierAcceptsRecordedGitHubBundle(t *testing.T) {
	bundle, err := os.ReadFile("testdata/release-1.2.1.bundle.json")
	if err != nil {
		t.Fatalf("read release bundle fixture: %v", err)
	}
	trustedJSON, err := os.ReadFile("testdata/github-trusted-root.json")
	if err != nil {
		t.Fatalf("read trusted root fixture: %v", err)
	}
	trusted, err := root.NewTrustedRootFromJSON(trustedJSON)
	if err != nil {
		t.Fatalf("parse trusted root fixture: %v", err)
	}
	payload, err := (&Verifier{trusted: trusted}).Verify(context.Background(), bundle)
	if err != nil {
		t.Fatalf("verify recorded release bundle: %v", err)
	}
	var statement struct {
		Predicate struct {
			Repository string `json:"repository"`
			Tag        string `json:"tag"`
		} `json:"predicate"`
		Subjects []struct {
			Name string `json:"name"`
		} `json:"subject"`
	}
	if err := json.Unmarshal(payload, &statement); err != nil {
		t.Fatalf("decode verified release statement: %v", err)
	}
	if statement.Predicate.Repository != "naterator/qbitctl" || statement.Predicate.Tag != "1.2.1" {
		t.Fatalf("statement predicate = %#v, want naterator/qbitctl 1.2.1", statement.Predicate)
	}
	var foundLinux bool
	for _, subject := range statement.Subjects {
		foundLinux = foundLinux || subject.Name == "qbitctl-linux-amd64"
	}
	if !foundLinux {
		t.Fatal("recorded statement did not include qbitctl-linux-amd64")
	}
}
