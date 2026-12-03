package docimport

import (
	"fmt"
	"strings"

	docx "github.com/mmonterroca/docxgo/v2"
	"github.com/mmonterroca/docxgo/v2/domain"
)

// DOCXConverter converts a DOCX document into Markdown.
type DOCXConverter struct{}

func (c *DOCXConverter) Convert(path string) (string, error) {
	doc, err := docx.OpenDocument(path)
	if err != nil {
		return "", fmt.Errorf("open docx: %w", err)
	}

	var sb strings.Builder

	// 1. Paragraphs and headings (paragraphs that are not part of a table)
	for _, para := range doc.Paragraphs() {
		var line strings.Builder
		for _, run := range para.Runs() {
			text := run.Text()
			if text == "" {
				continue
			}
			if run.Bold() && run.Italic() {
				text = "***" + text + "***"
			} else if run.Bold() {
				text = "**" + text + "**"
			} else if run.Italic() {
				text = "*" + text + "*"
			}
			line.WriteString(text)
		}
		content := strings.TrimSpace(line.String())
		if content == "" {
			continue
		}
		prefix := headingPrefix(styleName(para))
		sb.WriteString(prefix + content + "\n\n")
	}

	// 2. Tables
	for _, tbl := range doc.Tables() {
		var tableData [][]string
		for _, row := range tbl.Rows() {
			var rowCells []string
			for _, cell := range row.Cells() {
				var parts []string
				for _, p := range cell.Paragraphs() {
					if t := strings.TrimSpace(p.Text()); t != "" {
						parts = append(parts, t)
					}
				}
				rowCells = append(rowCells, strings.Join(parts, " "))
			}
			tableData = append(tableData, rowCells)
		}
		if len(tableData) == 0 {
			continue
		}
		sb.WriteString(RenderMarkdownTable(tableData))
		sb.WriteString("\n")
	}

	out := strings.TrimSpace(sb.String())
	if out == "" {
		return "", fmt.Errorf("document contains no content")
	}
	return out, nil
}

// styleName extracts the display name of a paragraph's style (best-effort).
func styleName(para domain.Paragraph) string {
	if para == nil {
		return ""
	}
	style := para.Style()
	if style == nil {
		return ""
	}
	if name := strings.TrimSpace(style.Name()); name != "" {
		return name
	}
	return style.ID()
}

func headingPrefix(style string) string {
	switch strings.ToLower(strings.TrimSpace(style)) {
	case "title", "heading1", "heading 1", "heading-1":
		return "# "
	case "heading2", "heading 2", "heading-2":
		return "## "
	case "heading3", "heading 3", "heading-3":
		return "### "
	case "heading4", "heading 4", "heading-4":
		return "#### "
	case "heading5", "heading 5", "heading-5":
		return "##### "
	case "heading6", "heading 6", "heading-6":
		return "###### "
	}
	return ""
}
