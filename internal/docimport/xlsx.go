package docimport

import (
	"fmt"
	"strings"

	"github.com/xuri/excelize/v2"
)

// XLSXConverter converts an XLSX workbook into Markdown (one table per sheet).
type XLSXConverter struct{}

func (c *XLSXConverter) Convert(path string) (string, error) {
	f, err := excelize.OpenFile(path)
	if err != nil {
		return "", fmt.Errorf("open xlsx: %w", err)
	}
	defer f.Close()

	var sb strings.Builder
	for _, sheet := range f.GetSheetList() {
		rowsIter, err := f.Rows(sheet)
		if err != nil {
			return "", fmt.Errorf("read rows from %s: %w", sheet, err)
		}
		var tableData [][]string
		for rowsIter.Next() {
			cols, err := rowsIter.Columns()
			if err != nil {
				_ = rowsIter.Close()
				return "", fmt.Errorf("read row in %s: %w", sheet, err)
			}
			tableData = append(tableData, cols)
		}
		_ = rowsIter.Close()

		if len(tableData) == 0 {
			continue
		}
		sb.WriteString(fmt.Sprintf("## %s\n\n", sheet))
		sb.WriteString(RenderMarkdownTable(tableData))
		sb.WriteString("\n")
	}

	out := strings.TrimSpace(sb.String())
	if out == "" {
		return "", fmt.Errorf("workbook contains no data")
	}
	return out, nil
}
