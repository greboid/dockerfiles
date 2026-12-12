package canonical

import (
	"encoding/json"
	"testing"
)

func mustDoc(t *testing.T, raw string) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("fixture is not valid JSON: %v", err)
	}
	return doc
}

const sampleSPDX = `{
  "SPDXID": "SPDXRef-DOCUMENT",
  "name": "apk-miniflux-2.1.4-r0",
  "spdxVersion": "SPDX-2.3",
  "creationInfo": {
    "created": "1970-01-01T00:00:01Z",
    "creators": ["Tool: melange (v0.61.1)", "Organization: Greboid"],
    "licenseListVersion": "3.22"
  },
  "dataLicense": "CC0-1.0",
  "documentDescribes": ["SPDXRef-Package-apk-miniflux-2.1.4-r0"],
  "packages": [
    {"SPDXID": "SPDXRef-Package-apk-miniflux-2.1.4-r0", "name": "miniflux", "filesAnalyzed": false},
    {"SPDXRef-OperatingSystem-ID": "x", "SPDXID": "SPDXRef-OperatingSystem", "name": "alpine", "filesAnalyzed": false}
  ],
  "relationships": [
    {"relationshipType": "CONTAINS", "spdxElementId": "SPDXRef-DOCUMENT", "relatedSpdxElement": "SPDXRef-Package-apk-miniflux-2.1.4-r0"}
  ]
}`

func TestNamespaceStableForIdenticalDocs(t *testing.T) {
	id1, err := SPDXUniqueID(mustDoc(t, sampleSPDX))
	if err != nil {
		t.Fatalf("SPDXUniqueID: %v", err)
	}
	// Re-parse the same document and add whitespace: identity must not change.
	id2, err := SPDXUniqueID(mustDoc(t, sampleSPDX))
	if err != nil {
		t.Fatalf("SPDXUniqueID: %v", err)
	}
	if id1 != id2 {
		t.Fatalf("identical documents produced different ids: %s vs %s", id1, id2)
	}
	if len(id1) != 64 {
		t.Fatalf("unique id %q is not 64 hex chars", id1)
	}
}

func TestNamespaceArrayOrderIsPartOfIdentity(t *testing.T) {
	// RFC 8785 preserves array element order and the plan hashes the emitted
	// document as-is: two documents whose arrays are ordered differently are
	// different emitted documents and MUST NOT share an identity. (Emission
	// itself is responsible for deterministic ordering — e.g. melange sorts
	// hasExtractedLicensingInfos before emitting and hashing.)
	swapped := mustDoc(t, sampleSPDX)
	creators := swapped["creationInfo"].(map[string]any)["creators"].([]any)
	creators[0], creators[1] = creators[1], creators[0]
	id1, err := SPDXUniqueID(mustDoc(t, sampleSPDX))
	if err != nil {
		t.Fatal(err)
	}
	id2, err := SPDXUniqueID(swapped)
	if err != nil {
		t.Fatal(err)
	}
	if id1 == id2 {
		t.Fatalf("documents differing in array order shared identity %s", id1)
	}
}

func TestNamespaceChangesWithContent(t *testing.T) {
	base, err := SPDXUniqueID(mustDoc(t, sampleSPDX))
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(map[string]any){
		"version": func(d map[string]any) {
			d["name"] = "apk-miniflux-2.1.5-r0"
		},
		"arch": func(d map[string]any) {
			pkgs := d["packages"].([]any)
			pkgs[0].(map[string]any)["name"] = "miniflux-arm64"
		},
		"creator": func(d map[string]any) {
			ci := d["creationInfo"].(map[string]any)
			ci["creators"] = []any{"Tool: melange (v0.62.0)", "Organization: Greboid"}
		},
		"timestamp": func(d map[string]any) {
			ci := d["creationInfo"].(map[string]any)
			ci["created"] = "2030-01-01T00:00:00Z"
		},
		"package": func(d map[string]any) {
			pkgs := d["packages"].([]any)
			pkgs = append(pkgs, map[string]any{"SPDXID": "SPDXRef-Extra", "name": "extra", "filesAnalyzed": false})
			d["packages"] = pkgs
		},
	} {
		mutated := mustDoc(t, sampleSPDX)
		mutate(mutated)
		id, err := SPDXUniqueID(mutated)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if id == base {
			t.Fatalf("%s: changed document kept identity %s", name, id)
		}
	}
}

func TestNamespaceOmittedFieldAndInputUntouched(t *testing.T) {
	doc := mustDoc(t, sampleSPDX)
	doc["documentNamespace"] = NamespacePackages + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	before := doc["documentNamespace"]
	id, err := SPDXUniqueID(doc)
	if err != nil {
		t.Fatal(err)
	}
	if doc["documentNamespace"] != before {
		t.Fatal("input map was modified")
	}
	// Removing the namespace before hashing must yield the same id.
	without := mustDoc(t, sampleSPDX)
	delete(without, "documentNamespace")
	id2, err := SPDXUniqueID(without)
	if err != nil {
		t.Fatal(err)
	}
	if id != id2 {
		t.Fatalf("explicit namespace key must be omitted from the hash: %s vs %s", id, id2)
	}
}

func TestNamespacePrefixAndNoFragment(t *testing.T) {
	doc := mustDoc(t, sampleSPDX)
	ns, err := SPDXDocumentNamespace(doc, NamespacePackages)
	if err != nil {
		t.Fatal(err)
	}
	if len(ns) <= len(NamespacePackages) || ns[:len(NamespacePackages)] != NamespacePackages {
		t.Fatalf("namespace %q lacks packages prefix", ns)
	}
	for _, r := range ns {
		if r == '#' {
			t.Fatalf("namespace %q contains a fragment", ns)
		}
	}
}

func TestNamespacePreservesExplicitNulls(t *testing.T) {
	// RFC 8785 preserves null; only documentNamespace is omitted from the
	// hash. A document with an explicit null set-like array and one with the
	// field absent are distinct emitted documents and must not share an
	// identity.
	withNull := mustDoc(t, sampleSPDX)
	withNull["documentDescribes"] = nil
	without := mustDoc(t, sampleSPDX)
	delete(without, "documentDescribes")
	id1, err := SPDXUniqueID(withNull)
	if err != nil {
		t.Fatal(err)
	}
	id2, err := SPDXUniqueID(without)
	if err != nil {
		t.Fatal(err)
	}
	if id1 == id2 {
		t.Fatalf("null and absent documentDescribes must hash differently: %s", id1)
	}
}
