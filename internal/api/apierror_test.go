package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		err  error
		want int
	}{
		{fmt.Errorf("document %q already exists", "x"), http.StatusConflict},
		{fmt.Errorf("document %q is already in the trash", "x"), http.StatusConflict},
		{fmt.Errorf("document %q not found", "x"), http.StatusNotFound},
		{errors.New("read current.md: no such file or directory"), http.StatusNotFound},
		{errors.New("insufficient role \"viewer\" (required \"editor\")"), http.StatusForbidden},
		{errors.New("something entirely unexpected"), http.StatusInternalServerError},
		{apiErr(http.StatusTeapot, "i'm a teapot"), http.StatusTeapot},
		{fmt.Errorf("wrapped: %w", apiErr(http.StatusGone, "gone")), http.StatusGone},
	}
	for _, tc := range cases {
		got := statusForErr(tc.err)
		if got != tc.want {
			t.Errorf("statusForErr(%v) = %d, want %d", tc.err, got, tc.want)
		}
	}
}

// Legacy fallback still answers for unclassified errors containing the old
// trigger words (documented behaviour until full migration).
func TestStatusForFallback(t *testing.T) {
	if got := statusForErr(errors.New("request locked by process")); got != http.StatusConflict {
		t.Fatalf("locked fallback = %d", got)
	}
}

// Round 2 review item 16: non-ASCII download filenames use an ASCII
// fallback + RFC 5987 filename*.
func TestContentDisposition(t *testing.T) {
	h := contentDisposition("report.md")
	if !strings.Contains(h, `filename="report.md"`) {
		t.Fatalf("missing ascii fallback: %s", h)
	}
	h = contentDisposition("月次レポート.md")
	if !strings.Contains(h, "filename*=") {
		t.Fatalf("missing filename*: %s", h)
	}
	if !strings.Contains(h, "%") {
		t.Fatalf("filename* not percent-encoded: %s", h)
	}
	// fallback must be pure printable ASCII
	parts := strings.SplitN(h, ";", 3)
	if !strings.HasPrefix(parts[1], " filename=") {
		t.Fatalf("unexpected structure: %s", h)
	}
	for _, r := range strings.TrimPrefix(parts[1], " filename=") {
		if r > 0x7E || r < 0x20 {
			t.Fatalf("fallback not ASCII: %s", h)
		}
	}
	if h2 := contentDisposition("./"); !strings.Contains(h2, "download") {
		t.Fatalf("empty fallback: %s", h2)
	}
}
