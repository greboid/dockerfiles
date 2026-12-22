package dockerpush

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseDigests(t *testing.T) {
	a := "sha256:" + strings.Repeat("a", 64)
	b := "sha256:" + strings.Repeat("b", 64)
	if got, err := parseDigests(a + ", " + b); err != nil || !reflect.DeepEqual(got, []string{a, b}) {
		t.Errorf("got %v, %v", got, err)
	}
	if got, err := parseDigests(" "); err != nil || got != nil {
		t.Errorf("empty input: got %v, %v", got, err)
	}
	for _, s := range []string{a + ",", ",", "," + b, "latest", a + " " + b} {
		if got, err := parseDigests(s); err == nil {
			t.Errorf("parseDigests(%q) = %v, want an error", s, got)
		}
	}
}

func TestImageName(t *testing.T) {
	for ref, want := range map[string]string{
		"reg.example.com/owner/image:1.2":  "reg.example.com/owner/image",
		"reg.example.com:5000/owner/image": "reg.example.com:5000/owner/image",
		"localhost:5000/image:dev":         "localhost:5000/image",
	} {
		if got := imageName(ref); got != want {
			t.Errorf("imageName(%q) = %q, want %q", ref, got, want)
		}
	}
}
