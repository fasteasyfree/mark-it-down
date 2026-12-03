package docimport

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestXLSXConvert(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data.xlsx")

	f := excelize.NewFile()
	defer f.Close()
	f.SetCellValue("Sheet1", "A1", "Name")
	f.SetCellValue("Sheet1", "B1", "Role")
	f.SetCellValue("Sheet1", "A2", "Alice")
	f.SetCellValue("Sheet1", "B2", "Engineer")
	f.SetCellValue("Sheet1", "A3", "Bob")
	f.SetCellValue("Sheet1", "B3", "Manager")
	if err := f.SaveAs(path); err != nil {
		t.Fatal(err)
	}

	out, err := (&XLSXConverter{}).Convert(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "## Sheet1") {
		t.Fatalf("missing sheet heading: %s", out)
	}
	if !strings.Contains(out, "| Name | Role |") {
		t.Fatalf("missing header row: %s", out)
	}
	if !strings.Contains(out, "| Alice | Engineer |") {
		t.Fatalf("missing data row: %s", out)
	}
}
