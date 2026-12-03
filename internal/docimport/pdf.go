package docimport

import (
	"fmt"
	"strings"

	"github.com/razvandimescu/gopdf/pdf"
)

// PDFConverter converts a PDF into Markdown (text + auto-detected tables).
type PDFConverter struct{}

func (c *PDFConverter) Convert(path string) (string, error) {
	doc, err := pdf.OpenFile(path)
	if err != nil {
		return "", fmt.Errorf("open pdf: %w", err)
	}
	// gopdf's Document has no Close method; the reader is not retained.

	var sb strings.Builder
	for i := 0; i < doc.NumPages(); i++ {
		page := doc.Page(i)
		if page == nil {
			continue
		}
		if i > 0 {
			sb.WriteString("\n---\n\n")
		}
		sb.WriteString(fmt.Sprintf("<!-- Page %d -->\n\n", i+1))

		if text, err := page.Text(); err == nil && strings.TrimSpace(text) != "" {
			sb.WriteString(strings.TrimSpace(text))
			sb.WriteString("\n\n")
		}

		if tables, err := page.Tables(); err == nil {
			for _, tbl := range tables {
				rows := tableRows(tbl)
				if len(rows) > 0 {
					sb.WriteString(RenderMarkdownTable(rows))
					sb.WriteString("\n")
				}
			}
		}
	}

	out := strings.TrimSpace(sb.String())
	if out == "" {
		return "", fmt.Errorf("pdf contains no extractable content")
	}
	return out, nil
}

// tableRows maps a detected gopdf Table to [][]string rows.
func tableRows(tbl pdf.Table) [][]string {
	if len(tbl.Rows) == 0 {
		return nil
	}
	maxCols := len(tbl.Columns)
	rows := make([][]string, 0, len(tbl.Rows))
	for _, row := range tbl.Rows {
		cells := make([]string, 0, maxCols)
		for colIdx := 0; colIdx < maxCols; colIdx++ {
			cells = append(cells, cellText(tbl, row, colIdx))
		}
		rows = append(rows, cells)
	}
	return rows
}

func cellText(tbl pdf.Table, row pdf.Row, colIdx int) string {
	for _, cell := range row.Cells {
		if cell.Column == colIdx {
			return strings.TrimSpace(cell.Text)
		}
	}
	return ""
}
