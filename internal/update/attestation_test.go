package update

import (
	"strings"
	"testing"
)

func TestMatchReleaseAssetBindsRepositoryTagAndDigest(t *testing.T) {
	payload := []byte(`{"_type":"https://in-toto.io/Statement/v1","predicateType":"https://in-toto.io/attestation/release/v0.2","predicate":{"repository":"naterator/notes","tag":"1.2.3"},"subject":[{"name":"notes-linux-amd64.gz","digest":{"sha256":"abc"}}]}`)
	if err := matchReleaseAsset(payload, "1.2.3", "sha256", "ref", "notes-linux-amd64.gz", "abc"); err == nil || !strings.Contains(err.Error(), "release tag object digest") {
		t.Fatalf("accepted mismatched ref digest: %v", err)
	}
	payload = []byte(`{"_type":"https://in-toto.io/Statement/v1","predicateType":"https://in-toto.io/attestation/release/v0.2","predicate":{"repository":"naterator/notes","tag":"1.2.3"},"subject":[{"name":"notes-linux-amd64.gz","digest":{"sha256":"abc","ref":"ref"}}]}`)
	if err := matchReleaseAsset(payload, "1.2.3", "ref", "ref", "notes-linux-amd64.gz", "abc"); err != nil {
		t.Fatal(err)
	}
}

func TestMatchReleaseAssetRejectsOtherRepository(t *testing.T) {
	payload := []byte(`{"_type":"https://in-toto.io/Statement/v1","predicateType":"https://in-toto.io/attestation/release/v0.2","predicate":{"repository":"naterator/qbitctl","tag":"1.2.3"},"subject":[{"name":"notes-linux-amd64","digest":{"sha256":"abc","ref":"ref"}}]}`)
	if err := matchReleaseAsset(payload, "1.2.3", "ref", "ref", "notes-linux-amd64", "abc"); err == nil || !strings.Contains(err.Error(), "different repository") {
		t.Fatalf("accepted other repository: %v", err)
	}
}
