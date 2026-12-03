package docimport

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCSVConvert(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data.csv")
	content := "Name,Role,Age\nAlice,Engineer,30\nBob,Manager,40\nCarol,Designer,35\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := (&CSVConverter{}).Convert(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "| Name | Role | Age |") {
		t.Fatalf("missing header row: %s", out)
	}
	if !strings.Contains(out, "| --- | --- | --- |") {
		t.Fatalf("missing separator row: %s", out)
	}
	if !strings.Contains(out, "| Alice | Engineer | 30 |") {
		t.Fatalf("missing data row: %s", out)
	}
}

func TestCSVConvertRagged(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ragged.csv")
	content := "A,B,C\n1,2\n3\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := (&CSVConverter{}).Convert(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "| 1 | 2 |  |") {
		t.Fatalf("missing padded ragged row: %s", out)
	}
}

func TestCSVConvertEscapesPipes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pipes.csv")
	content := "A,B\n1|2,3\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := (&CSVConverter{}).Convert(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "| 1|2 |") {
		t.Fatalf("pipes should be escaped: %s", out)
	}
}

func TestCSVConvertEmpty(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "empty.csv")
	if err := os.WriteFile(path, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := (&CSVConverter{}).Convert(path); err == nil {
		t.Fatal("expected error for empty csv")
	}
}
