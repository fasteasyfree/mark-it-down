package docimport

import (
	"encoding/csv"
	"fmt"
	"os"
	"strings"
)

// CSVConverter converts a CSV file into a Markdown table.
type CSVConverter struct{}

func (c *CSVConverter) Convert(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open csv: %w", err)
	}
	defer f.Close()

	// AllowLazyQuotes + -1 fields-per-record tolerate ragged rows.
	r := csv.NewReader(f)
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	rows, err := r.ReadAll()
	if err != nil {
		return "", fmt.Errorf("read csv: %w", err)
	}
	if len(rows) == 0 {
		return "", fmt.Errorf("csv file is empty")
	}

	// First row is the header (GFM table); pad ragged rows.
	maxCols := 0
	for _, r := range rows {
		if len(r) > maxCols {
			maxCols = len(r)
		}
	}
	for i, r := range rows {
		if len(r) < maxCols {
			padded := make([]string, maxCols)
			copy(padded, r)
			rows[i] = padded
		}
	}

	var sb strings.Builder
	sb.WriteString(RenderMarkdownTable(rows))
	return strings.TrimSpace(sb.String()), nil
}
