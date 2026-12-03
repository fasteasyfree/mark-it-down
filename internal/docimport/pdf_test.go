package docimport

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeMinimalPDF generates a 1-page PDF with the given text. The format is
// intentionally minimal (a single Helvetica text object) so the test fixture
// is self-contained and needs no extra dependencies.
func writeMinimalPDF(t *testing.T, path, text string) {
	t.Helper()
	stream := fmt.Sprintf("BT /F1 12 Tf 100 700 Td (%s) Tj ET", text)
	objs := [][]byte{}
	objs = append(objs, []byte("<< /Type /Catalog /Pages 2 0 R >>"))
	objs = append(objs, []byte("<< /Type /Pages /Kids [3 0 R] /Count 1 >>"))
	objs = append(objs, []byte("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>"))
	objs = append(objs, []byte(fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream)))
	objs = append(objs, []byte("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"))

	out := []byte("%PDF-1.4\n")
	offsets := make([]int, 0)
	for i, obj := range objs {
		offsets = append(offsets, len(out))
		out = append(out, []byte(fmt.Sprintf("%d 0 obj\n", i+1))...)
		out = append(out, obj...)
		out = append(out, []byte("\nendobj\n")...)
	}
	xrefStart := len(out)
	out = append(out, []byte(fmt.Sprintf("xref\n0 %d\n", len(objs)+1))...)
	out = append(out, []byte("0000000000 65535 f \n")...)
	for _, off := range offsets {
		out = append(out, []byte(fmt.Sprintf("%010d 00000 n \n", off))...)
	}
	out = append(out, []byte(fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xrefStart))...)

	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPDFConvert(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.pdf")
	writeMinimalPDF(t, path, "Hello PDF World")

	out, err := (&PDFConverter{}).Convert(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Hello PDF World") {
		t.Fatalf("missing text: %s", out)
	}
	if !strings.Contains(out, "Page 1") {
		t.Fatalf("missing page marker: %s", out)
	}
}

func TestPDFConvertMissingFile(t *testing.T) {
	if _, err := (&PDFConverter{}).Convert(filepath.Join(t.TempDir(), "nope.pdf")); err == nil {
		t.Fatal("expected error for missing pdf")
	}
}
