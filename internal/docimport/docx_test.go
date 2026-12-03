package docimport

import (
	"path/filepath"
	"strings"
	"testing"

	docx "github.com/mmonterroca/docxgo/v2"
)

func TestDOCXConvert(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.docx")

	doc := docx.NewDocument()
	p, _ := doc.AddParagraph()
	r, _ := p.AddRun()
	r.SetText("Hello World")
	r.SetBold(true)
	t2, _ := doc.AddTable(2, 2)
	c, _ := t2.Row(0)
	cell, _ := c.Cell(0)
	p2, _ := cell.AddParagraph()
	r2, _ := p2.AddRun()
	r2.SetText("Cell A")
	if err := doc.SaveAs(path); err != nil {
		t.Fatal(err)
	}

	out, err := (&DOCXConverter{}).Convert(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "**Hello World**") {
		t.Fatalf("missing bold paragraph: %s", out)
	}
	if !strings.Contains(out, "Cell A") {
		t.Fatalf("missing table cell: %s", out)
	}
}
