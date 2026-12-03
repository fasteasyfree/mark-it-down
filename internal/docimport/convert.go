// Package docimport converts files in the import folder to Markdown and adds
// them to the library (spec §utility).
//
// Supported formats: PDF, DOCX, XLSX, CSV. Files are converted with a
// per-format Converter; the batch job walks the import folder, converts and
// creates a document per file, then moves the original into the completed/
// subdirectory.
package docimport

import (
	"fmt"
	"strings"
)

// Converter turns a single file into Markdown.
type Converter interface {
	// Convert reads the file at path and returns the markdown content.
	Convert(path string) (string, error)
}

// RenderMarkdownTable turns a 2D slice of rows into a GFM Markdown table.
func RenderMarkdownTable(rows [][]string) string {
	if len(rows) == 0 {
		return ""
	}
	maxCols := 0
	for _, r := range rows {
		if len(r) > maxCols {
			maxCols = len(r)
		}
	}
	if maxCols == 0 {
		return ""
	}
	var sb strings.Builder
	for rowIdx, row := range rows {
		sb.WriteString("|")
		for colIdx := 0; colIdx < maxCols; colIdx++ {
			cell := ""
			if colIdx < len(row) {
				cell = strings.ReplaceAll(row[colIdx], "|", "\\|")
				cell = strings.ReplaceAll(cell, "\n", " ")
				cell = strings.TrimSpace(cell)
			}
			sb.WriteString(fmt.Sprintf(" %s |", cell))
		}
		sb.WriteString("\n")
		if rowIdx == 0 {
			sb.WriteString("|")
			for colIdx := 0; colIdx < maxCols; colIdx++ {
				sb.WriteString(" --- |")
			}
			sb.WriteString("\n")
		}
	}
	return sb.String()
}

// Converters maps a lowercase file extension (including the dot) to its
// converter. Order matters: CSV is matched before generic text.
var Converters = map[string]Converter{
	".pdf":  &PDFConverter{},
	".docx": &DOCXConverter{},
	".xlsx": &XLSXConverter{},
	".csv":  &CSVConverter{},
}

// ConverterFor returns the converter for the given extension, or nil if the
// format is unsupported.
func ConverterFor(ext string) Converter {
	return Converters[strings.ToLower(ext)]
}
