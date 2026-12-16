package project

import "testing"

func TestEvidenceSnapshot_LegacyDigestIsUnchangedByUnsetCollectionMode(t *testing.T) {
	snapshot := EvidenceSnapshot{Version: 1, ProjectID: "synthetic"}
	const legacyJSON = `{"Version":1,"ProjectID":"synthetic","ManifestHash":"","Repositories":null,"Owners":null,"Digest":""}`
	legacy, err := snapshotHash(snapshot)
	if err != nil || legacy != digestText(legacyJSON) {
		t.Fatalf("legacy evidence digest = %q, %v", legacy, err)
	}
	snapshot.CollectionMode = checkoutCollectionMode
	checkout, err := snapshotHash(snapshot)
	if err != nil || checkout == legacy {
		t.Fatalf("checkout collection mode is missing from the evidence digest: %q, %v", checkout, err)
	}
}
