package print

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"
	"time"
)

func TestRenderDOCXProducesEscapedWordDocument(t *testing.T) {
	f, err := Load([]byte("name: invoice\nfor: {record: Sale}\npaper: a4\ntext: |\n  {{ .doc.name }}\n  {{ .doc.note }}\n"))
	if err != nil {
		t.Fatal(err)
	}
	data := Data{Doc: map[string]any{"name": "INV-1", "note": "Tea & cake <ok>"}, Now: time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)}
	docx, err := f.RenderDOCX(data, Options{})
	if err != nil {
		t.Fatal(err)
	}
	reader, err := zip.NewReader(bytes.NewReader(docx), int64(len(docx)))
	if err != nil {
		t.Fatalf("open DOCX zip: %v", err)
	}
	var document string
	for _, file := range reader.File {
		if file.Name != "word/document.xml" {
			continue
		}
		stream, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, readErr := io.ReadAll(stream)
		_ = stream.Close()
		if readErr != nil {
			t.Fatal(readErr)
		}
		document = string(content)
	}
	if !strings.Contains(document, "INV-1") || !strings.Contains(document, "Tea &amp; cake &lt;ok&gt;") {
		t.Fatalf("Word document XML missing escaped text: %s", document)
	}
}

func TestRenderDOCXUsesStructuredBlocksAndTemplateFields(t *testing.T) {
	f, err := Load([]byte(`name: request
for: {record: Service Request}
paper: a4
text: fallback
docx:
  blocks:
    - type: title
      text: "Request {{ .doc.name }}"
    - type: heading
      text: "{{ .doc.priority }} work"
    - type: quote
      text: "{{ .doc.description }}"
    - type: divider
      text: ""
    - type: paragraph
      text: "{{ .doc.requester }}"
`))
	if err != nil {
		t.Fatal(err)
	}
	docx, err := f.RenderDOCX(Data{Doc: map[string]any{"name": "SR-4", "priority": "Urgent", "description": "Repair & restore", "requester": "Nia"}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	reader, err := zip.NewReader(bytes.NewReader(docx), int64(len(docx)))
	if err != nil {
		t.Fatal(err)
	}
	var document string
	for _, file := range reader.File {
		if file.Name != "word/document.xml" {
			continue
		}
		stream, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, readErr := io.ReadAll(stream)
		_ = stream.Close()
		if readErr != nil {
			t.Fatal(readErr)
		}
		document = string(content)
	}
	for _, want := range []string{"Request SR-4", "<w:sz w:val=\"36\"/>", "<w:sz w:val=\"28\"/>", "Repair &amp; restore", "<w:pBdr>", "Nia"} {
		if !strings.Contains(document, want) {
			t.Errorf("Word document XML missing %q: %s", want, document)
		}
	}
}

func TestLoadRejectsUnsafeDOCXBlockTemplate(t *testing.T) {
	_, err := Load([]byte("name: request\nfor: {record: Service Request}\npaper: a4\ntext: fallback\ndocx:\n  blocks:\n    - type: paragraph\n      text: '{{ call .doc.function }}'\n"))
	if err == nil || !strings.Contains(err.Error(), ErrTemplateInvalid) {
		t.Fatalf("unsafe Word block template was accepted: %v", err)
	}
}
