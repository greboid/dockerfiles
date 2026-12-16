package apkindex

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"maps"
	"slices"
	"testing"
)

// Build returns an APKINDEX.tar.gz laid out like a signed index: a signature
// stream, then the index stream.
func build(t *testing.T, index string) []byte {
	t.Helper()
	var out bytes.Buffer
	for _, m := range []struct{ name, body string }{{".SIGN.RSA.key.rsa.pub", "sig"}, {"APKINDEX", index}} {
		gw := gzip.NewWriter(&out)
		tw := tar.NewWriter(gw)
		if err := tw.WriteHeader(&tar.Header{Name: m.name, Mode: 0o644, Size: int64(len(m.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(m.body)); err != nil {
			t.Fatal(err)
		}
		// A signed index has no end-of-archive marker after the signature.
		if err := tw.Flush(); err != nil {
			t.Fatal(err)
		}
		if m.name == "APKINDEX" {
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
		}
		if err := gw.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return out.Bytes()
}

func TestMemberAndVersions(t *testing.T) {
	gz := build(t, "C:x\nP:tool\nV:1.0-r0\nA:x86_64\n\nP:tool\nV:1.1-r0\n\nP:other\nV:2-r1\n\nP:noversion\n")
	index, err := Member(gz)
	if err != nil {
		t.Fatal(err)
	}
	got := Versions(index)
	want := map[string][]string{"tool": {"1.0-r0", "1.1-r0"}, "other": {"2-r1"}}
	if !maps.EqualFunc(got, want, slices.Equal) {
		t.Errorf("got %v, want %v", got, want)
	}
	if _, err := Member(build(t, "")[:10]); err == nil {
		t.Error("truncated archive should fail")
	}
}
