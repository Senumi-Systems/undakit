package print

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"strings"
)

// RenderDOCX renders the format's text template into a minimal Office Open XML
// Word document. The existing template remains the source of truth, so packs
// and tenant configuration keep the same ownership and validation rules.
func (f *Format) RenderDOCX(data Data, opt Options) ([]byte, error) {
	var body strings.Builder
	blocks := f.Docx
	if blocks == nil {
		text, err := f.RenderText(data, opt)
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(text, "\n") {
			if err := writeDOCXBlock(&body, DOCXBlock{Type: "paragraph", Text: line}); err != nil {
				return nil, err
			}
		}
	} else {
		for _, block := range blocks.Blocks {
			if block.Type == "divider" {
				body.WriteString(`<w:p><w:pPr><w:pBdr><w:bottom w:val="single" w:sz="6" w:space="1" w:color="AAB4C0"/></w:pBdr></w:pPr></w:p>`)
				continue
			}
			fragment := *f
			fragment.Text = block.Text
			text, err := fragment.RenderText(data, opt)
			if err != nil {
				return nil, err
			}
			if err := writeDOCXBlock(&body, DOCXBlock{Type: block.Type, Text: text}); err != nil {
				return nil, err
			}
			if body.Len() > MaxOutputBytes {
				return nil, fmt.Errorf("%s: Word document exceeds %d bytes", ErrRenderFailed, MaxOutputBytes)
			}
		}
	}
	if body.Len() > MaxOutputBytes {
		return nil, fmt.Errorf("%s: Word document exceeds %d bytes", ErrRenderFailed, MaxOutputBytes)
	}
	document := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body.String() + `<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440" w:header="720" w:footer="720" w:gutter="0"/></w:sectPr></w:body></w:document>`

	var output bytes.Buffer
	writer := zip.NewWriter(&output)
	files := []struct{ name, content string }{
		{"[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`},
		{"_rels/.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/document.xml", document},
	}
	for _, file := range files {
		entry, err := writer.Create(file.name)
		if err != nil {
			_ = writer.Close()
			return nil, fmt.Errorf("create DOCX part %s: %w", file.name, err)
		}
		if _, err := entry.Write([]byte(file.content)); err != nil {
			_ = writer.Close()
			return nil, fmt.Errorf("write DOCX part %s: %w", file.name, err)
		}
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("finish DOCX document: %w", err)
	}
	return output.Bytes(), nil
}

func writeDOCXBlock(body *strings.Builder, block DOCXBlock) error {
	if body.Len()+len(block.Text) > MaxOutputBytes {
		return fmt.Errorf("%s: Word document exceeds %d bytes", ErrRenderFailed, MaxOutputBytes)
	}
	body.WriteString(`<w:p>`)
	switch block.Type {
	case "title":
		body.WriteString(`<w:pPr><w:spacing w:after="240"/></w:pPr><w:r><w:rPr><w:b/><w:sz w:val="36"/></w:rPr>`)
	case "heading":
		body.WriteString(`<w:pPr><w:spacing w:before="200" w:after="100"/></w:pPr><w:r><w:rPr><w:b/><w:sz w:val="28"/></w:rPr>`)
	case "quote":
		body.WriteString(`<w:pPr><w:ind w:left="480"/><w:spacing w:before="100" w:after="100"/></w:pPr><w:r><w:rPr><w:i/><w:color w:val="52616F"/></w:rPr>`)
	case "field":
		label, value, found := strings.Cut(block.Text, ":")
		if found {
			body.WriteString(`<w:pPr><w:spacing w:after="100"/></w:pPr><w:r><w:rPr><w:b/><w:color w:val="526575"/></w:rPr><w:t xml:space="preserve">`)
			if err := xml.EscapeText(body, []byte(strings.TrimSpace(label)+":")); err != nil {
				return fmt.Errorf("escape field label: %w", err)
			}
			body.WriteString(`</w:t></w:r><w:r><w:rPr><w:color w:val="1F3246"/></w:rPr><w:t xml:space="preserve">`)
			if err := xml.EscapeText(body, []byte(strings.TrimSpace(value))); err != nil {
				return fmt.Errorf("escape field value: %w", err)
			}
			body.WriteString(`</w:t></w:r></w:p>`)
			return nil
		}
		body.WriteString(`<w:r><w:rPr><w:b/><w:color w:val="526575"/></w:rPr>`)
	default:
		body.WriteString(`<w:r>`)
	}
	body.WriteString(`<w:t xml:space="preserve">`)
	if err := xml.EscapeText(body, []byte(block.Text)); err != nil {
		return fmt.Errorf("escape document text: %w", err)
	}
	body.WriteString(`</w:t></w:r></w:p>`)
	return nil
}
