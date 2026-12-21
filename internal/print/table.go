package print

import (
	"bytes"
	"fmt"
	"strings"
	"time"

	"github.com/go-pdf/fpdf"
)

// RenderTablePDF creates a paginated landscape report for exported table rows.
// It repeats the column header and page number footer on every page.
func RenderTablePDF(title, subtitle string, headers []string, rows [][]string, now time.Time) ([]byte, error) {
	if len(headers) == 0 || len(headers) > 21 {
		return nil, fmt.Errorf("table PDF requires between 1 and 21 columns")
	}
	pdf := fpdf.New("L", "mm", "A4", "")
	pdf.SetMargins(14, 12, 14)
	pdf.SetAutoPageBreak(true, 14)
	pdf.AliasNbPages("")
	pdf.SetFooterFunc(func() {
		pdf.SetY(-10)
		pdf.SetFont("Helvetica", "", 8)
		pdf.SetTextColor(108, 119, 130)
		pdf.CellFormat(0, 5, latin1(pdf, fmt.Sprintf("Generated %s  ·  Page %d of {nb}", now.Format("02 Jan 2006, 15:04 UTC"), pdf.PageNo())), "", 0, "R", false, 0, "")
	})
	width, _ := pdf.GetPageSize()
	columnWidth := (width - 28) / float64(len(headers))
	addPage := func() {
		pdf.AddPage()
		pdf.SetFont("Helvetica", "B", 18)
		pdf.SetTextColor(31, 50, 70)
		pdf.CellFormat(0, 9, latin1(pdf, title), "", 1, "L", false, 0, "")
		if subtitle != "" {
			pdf.SetFont("Helvetica", "", 9)
			pdf.SetTextColor(82, 101, 117)
			pdf.MultiCell(0, 5, latin1(pdf, subtitle), "", "L", false)
		}
		pdf.Ln(3)
		pdf.SetFillColor(235, 240, 244)
		pdf.SetDrawColor(211, 219, 226)
		pdf.SetFont("Helvetica", "B", 8)
		pdf.SetTextColor(31, 50, 70)
		for _, header := range headers {
			pdf.CellFormat(columnWidth, 8, latin1(pdf, tableCell(header, columnWidth)), "1", 0, "L", true, 0, "")
		}
		pdf.Ln(-1)
	}
	addPage()
	for rowIndex, row := range rows {
		if pdf.GetY() > 185 {
			addPage()
		}
		if rowIndex%2 == 1 {
			pdf.SetFillColor(248, 250, 252)
		} else {
			pdf.SetFillColor(255, 255, 255)
		}
		pdf.SetFont("Helvetica", "", 8)
		pdf.SetTextColor(42, 52, 62)
		for colIndex := range headers {
			value := ""
			if colIndex < len(row) {
				value = row[colIndex]
			}
			pdf.CellFormat(columnWidth, 7, latin1(pdf, tableCell(value, columnWidth)), "LRB", 0, "L", true, 0, "")
		}
		pdf.Ln(-1)
	}
	var output bytes.Buffer
	if err := pdf.Output(&output); err != nil {
		return nil, fmt.Errorf("%s: %w", ErrRenderFailed, err)
	}
	return output.Bytes(), nil
}

func tableCell(value string, width float64) string {
	value = strings.Join(strings.Fields(value), " ")
	maxRunes := int(width * 1.15)
	if maxRunes < 8 {
		maxRunes = 8
	}
	runes := []rune(value)
	if len(runes) <= maxRunes {
		return value
	}
	return string(runes[:maxRunes-1]) + "…"
}
