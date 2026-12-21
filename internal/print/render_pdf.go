package print

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/go-pdf/fpdf"
)

// RenderPDF uses structured layout blocks for formal documents and keeps the
// text layout for legacy and thermal formats. fpdf is pure Go (no CGO).
func (f *Format) RenderPDF(data Data, opt Options) ([]byte, error) {
	if f.Docx != nil {
		return f.renderStructuredPDF(data, opt)
	}
	txt, err := f.RenderText(data, opt)
	if err != nil {
		return nil, err
	}
	cols := Columns(f.Paper)
	const size, lineH = 9.0, 4.0
	// Courier advance is 0.6em; 1pt = 1/72in.
	charMM := size * 0.6 * 25.4 / 72
	width := float64(cols)*charMM + 10
	pdf := fpdf.NewCustom(&fpdf.InitType{UnitStr: "mm", Size: fpdf.SizeType{Wd: width, Ht: 297}})
	if f.Paper == "a4" {
		pdf = fpdf.New("P", "mm", "A4", "")
	}
	pdf.SetMargins(5, 5, 5)
	pdf.SetAutoPageBreak(true, 5)
	pdf.SetFont("Courier", "", size)
	pdf.AddPage()
	for _, l := range strings.Split(strings.TrimRight(txt, "\n"), "\n") {
		pdf.CellFormat(0, lineH, latin1(pdf, l), "", 1, "L", false, 0, "")
	}
	var b bytes.Buffer
	if err := pdf.Output(&b); err != nil {
		return nil, fmt.Errorf("%s: %w", ErrRenderFailed, err)
	}
	return b.Bytes(), nil
}

// renderStructuredPDF uses the same bounded, typed layout blocks as the Word
// template. This keeps configured PDF and DOCX documents visually consistent
// without interpreting tenant HTML or CSS in the Engine.
func (f *Format) renderStructuredPDF(data Data, opt Options) ([]byte, error) {
	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.SetMargins(20, 18, 20)
	pdf.SetAutoPageBreak(true, 18)
	pdf.AliasNbPages("")
	pdf.SetFooterFunc(func() {
		pdf.SetY(-12)
		pdf.SetFont("Helvetica", "", 8)
		pdf.SetTextColor(112, 122, 132)
		stamp := "Generated from the current record"
		if !data.Now.IsZero() {
			stamp += " · " + data.Now.Format("2006-01-02 15:04")
		}
		pdf.CellFormat(0, 5, latin1(pdf, fmt.Sprintf("%s  ·  Page %d of {nb}", stamp, pdf.PageNo())), "", 0, "R", false, 0, "")
	})
	pdf.AddPage()
	for _, block := range f.Docx.Blocks {
		if block.Type == "divider" {
			pdf.Ln(2)
			pdf.SetDrawColor(201, 210, 220)
			pdf.Line(20, pdf.GetY(), 190, pdf.GetY())
			pdf.Ln(6)
			continue
		}
		fragment := *f
		fragment.Text = block.Text
		value, err := fragment.RenderText(data, opt)
		if err != nil {
			return nil, err
		}
		value = strings.TrimSpace(value)
		switch block.Type {
		case "title":
			pdf.SetFont("Times", "B", 25)
			pdf.SetTextColor(31, 50, 70)
			pdf.MultiCell(0, 10.5, latin1(pdf, value), "", "L", false)
			pdf.Ln(2)
		case "heading":
			pdf.Ln(5)
			pdf.SetFont("Helvetica", "B", 9)
			pdf.SetTextColor(40, 80, 112)
			pdf.MultiCell(0, 5.5, strings.ToUpper(latin1(pdf, value)), "", "L", false)
			pdf.SetDrawColor(201, 210, 220)
			pdf.Line(20, pdf.GetY()+1, 190, pdf.GetY()+1)
			pdf.Ln(5)
		case "field":
			label, fieldValue, found := strings.Cut(value, ":")
			if !found {
				label, fieldValue = value, ""
			}
			pdf.SetFont("Helvetica", "B", 9)
			pdf.SetTextColor(82, 101, 117)
			pdf.CellFormat(44, 6.5, latin1(pdf, strings.TrimSpace(label)+":"), "", 0, "L", false, 0, "")
			pdf.SetFont("Helvetica", "", 10)
			pdf.SetTextColor(31, 50, 70)
			pdf.MultiCell(0, 6.5, latin1(pdf, strings.TrimSpace(fieldValue)), "", "L", false)
			pdf.SetDrawColor(228, 233, 238)
			pdf.Line(20, pdf.GetY()+1, 190, pdf.GetY()+1)
			pdf.Ln(3)
		case "quote":
			pdf.SetFont("Helvetica", "I", 10)
			pdf.SetTextColor(82, 97, 111)
			pdf.SetX(25)
			pdf.MultiCell(160, 5.5, latin1(pdf, value), "", "L", false)
			pdf.Ln(2)
		default:
			pdf.SetFont("Helvetica", "", 10)
			pdf.SetTextColor(43, 52, 61)
			pdf.MultiCell(0, 5.5, latin1(pdf, value), "", "L", false)
			pdf.Ln(1.5)
		}
		if pdf.Error() != nil {
			return nil, fmt.Errorf("%s: %w", ErrRenderFailed, pdf.Error())
		}
	}
	var b bytes.Buffer
	if err := pdf.Output(&b); err != nil {
		return nil, fmt.Errorf("%s: %w", ErrRenderFailed, err)
	}
	return b.Bytes(), nil
}

func latin1(p *fpdf.Fpdf, s string) string { return p.UnicodeTranslatorFromDescriptor("")(s) }
