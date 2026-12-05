package rag

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// TextParser returns valid UTF-8 text without changing its paragraph structure.
type TextParser struct{}

func (TextParser) Parse(_ context.Context, _ string, data []byte) (string, error) {
	if !utf8.Valid(data) {
		return strings.ToValidUTF8(string(data), " "), nil
	}
	return strings.TrimSpace(string(data)), nil
}

// PDFParser uses Poppler's pdftotext executable when it is installed.
type PDFParser struct {
	Binary string
}

func (parser PDFParser) Parse(ctx context.Context, _ string, data []byte) (string, error) {
	binary := parser.Binary
	if binary == "" {
		var err error
		binary, err = exec.LookPath("pdftotext")
		if err != nil {
			return "", fmt.Errorf("rag: PDF parsing requires pdftotext (Poppler): %w", err)
		}
	}
	command := exec.CommandContext(ctx, binary, "-", "-")
	command.Stdin = bytes.NewReader(data)
	var output boundedOutput
	command.Stdout = &output
	err := command.Run()
	if err != nil {
		return "", fmt.Errorf("rag: extract PDF text: %w", err)
	}
	return strings.TrimSpace(output.String()), nil
}

// OfficeParser extracts text from DOCX, PPTX, and XLSX Open XML documents.
type OfficeParser struct{}

const maxOfficeExpandedBytes int64 = 32 << 20

type zipByteBudget struct {
	remaining int64
}

func (budget *zipByteBudget) open(file *zip.File) (io.ReadCloser, error) {
	if budget.remaining < 0 {
		return nil, fmt.Errorf("rag: Office archive exceeds 32 MiB of expanded content")
	}
	rc, err := file.Open()
	if err != nil {
		return nil, err
	}
	return &limitedZipReader{reader: rc, budget: budget}, nil
}

type limitedZipReader struct {
	reader io.ReadCloser
	budget *zipByteBudget
}

func (limited *limitedZipReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	limit := limited.budget.remaining + 1
	if limit <= 0 {
		return 0, fmt.Errorf("rag: Office archive exceeds 32 MiB of expanded content")
	}
	if int64(len(p)) > limit {
		p = p[:limit]
	}
	n, err := limited.reader.Read(p)
	limited.budget.remaining -= int64(n)
	if limited.budget.remaining < 0 {
		return n, fmt.Errorf("rag: Office archive exceeds 32 MiB of expanded content")
	}
	return n, err
}

func (limited *limitedZipReader) Close() error {
	return limited.reader.Close()
}

func (OfficeParser) Parse(ctx context.Context, filename string, data []byte) (string, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("rag: open Office document: %w", err)
	}
	var size uint64
	if len(archive.File) > 4096 {
		return "", fmt.Errorf("rag: Office archive contains too many entries")
	}
	for _, file := range archive.File {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if file.UncompressedSize64 > uint64(maxOfficeExpandedBytes) || size+file.UncompressedSize64 > uint64(maxOfficeExpandedBytes) {
			return "", fmt.Errorf("rag: Office archive exceeds 32 MiB of expanded content")
		}
		size += file.UncompressedSize64
	}
	budget := &zipByteBudget{remaining: maxOfficeExpandedBytes}
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".docx":
		return parseWord(archive, budget)
	case ".pptx":
		return parsePresentation(archive, budget)
	case ".xlsx":
		return parseWorkbook(archive, budget)
	default:
		return "", fmt.Errorf("rag: unsupported Office document %q", filepath.Ext(filename))
	}
}

// NewDefaultParserRegistry registers text, PDF, and Office document parsers.
func NewDefaultParserRegistry() *ParserRegistry {
	registry := NewParserRegistry()
	text := TextParser{}
	for _, extension := range []string{"txt", "md", "markdown", "csv", "json", "yaml", "yml", "log"} {
		_ = registry.Register(extension, text)
	}
	office := OfficeParser{}
	for _, extension := range []string{"docx", "pptx", "xlsx"} {
		_ = registry.Register(extension, office)
	}
	_ = registry.Register("pdf", PDFParser{})
	for _, extension := range []string{"png", "jpg", "jpeg", "tif", "tiff", "bmp", "webp"} {
		_ = registry.Register(extension, OCRParser{})
	}
	return registry
}

func parseWord(archive *zip.Reader, budget *zipByteBudget) (string, error) {
	files := make([]*zip.File, 0)
	for _, file := range archive.File {
		name := file.Name
		if name == "word/document.xml" || (strings.HasPrefix(name, "word/header") || strings.HasPrefix(name, "word/footer")) && strings.HasSuffix(name, ".xml") {
			files = append(files, file)
		}
	}
	return extractOfficeFiles(files, "word document", budget)
}

func parsePresentation(archive *zip.Reader, budget *zipByteBudget) (string, error) {
	files := make([]*zip.File, 0)
	for _, file := range archive.File {
		name := file.Name
		if strings.HasPrefix(name, "ppt/slides/slide") && strings.HasSuffix(name, ".xml") {
			files = append(files, file)
		}
	}
	return extractOfficeFiles(files, "presentation", budget)
}

func parseWorkbook(archive *zip.Reader, budget *zipByteBudget) (string, error) {
	shared := make([]string, 0)
	for _, file := range archive.File {
		if file.Name != "xl/sharedStrings.xml" {
			continue
		}
		reader, err := budget.open(file)
		if err != nil {
			return "", err
		}
		shared, err = parseSharedStrings(reader)
		_ = reader.Close()
		if err != nil {
			return "", err
		}
		break
	}
	sheets := make([]*zip.File, 0)
	for _, file := range archive.File {
		if strings.HasPrefix(file.Name, "xl/worksheets/sheet") && strings.HasSuffix(file.Name, ".xml") {
			sheets = append(sheets, file)
		}
	}
	sort.Slice(sheets, func(i, j int) bool { return sheets[i].Name < sheets[j].Name })
	parts := make([]string, 0, len(sheets))
	for _, file := range sheets {
		reader, err := budget.open(file)
		if err != nil {
			return "", err
		}
		content, parseErr := parseSheet(reader, shared)
		_ = reader.Close()
		if parseErr != nil {
			return "", parseErr
		}
		if content != "" {
			parts = append(parts, content)
		}
	}
	return strings.Join(parts, "\n\n"), nil
}

func extractOfficeFiles(files []*zip.File, label string, budget *zipByteBudget) (string, error) {
	if len(files) == 0 {
		return "", fmt.Errorf("rag: %s contains no readable XML parts", label)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	parts := make([]string, 0, len(files))
	for _, file := range files {
		reader, err := budget.open(file)
		if err != nil {
			return "", err
		}
		content, parseErr := extractXMLText(reader)
		_ = reader.Close()
		if parseErr != nil {
			return "", parseErr
		}
		if content != "" {
			parts = append(parts, content)
		}
	}
	return strings.Join(parts, "\n\n"), nil
}

func extractXMLText(reader io.Reader) (string, error) {
	decoder := xml.NewDecoder(reader)
	var output strings.Builder
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "t" {
			continue
		}
		var value string
		if err := decoder.DecodeElement(&value, &start); err != nil {
			return "", err
		}
		if value = strings.TrimSpace(value); value != "" {
			if output.Len() > 0 {
				output.WriteByte(' ')
			}
			output.WriteString(value)
		}
	}
	return strings.TrimSpace(output.String()), nil
}

func parseSharedStrings(reader io.Reader) ([]string, error) {
	decoder := xml.NewDecoder(reader)
	values := make([]string, 0)
	var current strings.Builder
	inItem := false
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return values, nil
		}
		if err != nil {
			return nil, err
		}
		switch value := token.(type) {
		case xml.StartElement:
			if value.Name.Local == "si" {
				inItem = true
				current.Reset()
			}
			if inItem && value.Name.Local == "t" {
				var text string
				if err := decoder.DecodeElement(&text, &value); err != nil {
					return nil, err
				}
				current.WriteString(text)
			}
		case xml.EndElement:
			if value.Name.Local == "si" && inItem {
				values = append(values, current.String())
				inItem = false
			}
		}
	}
}

func parseSheet(reader io.Reader, shared []string) (string, error) {
	decoder := xml.NewDecoder(reader)
	lines := make([]string, 0)
	var row []string
	var cellValue strings.Builder
	cellType := ""
	inCell := false
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return strings.Join(lines, "\n"), nil
		}
		if err != nil {
			return "", err
		}
		switch value := token.(type) {
		case xml.StartElement:
			switch value.Name.Local {
			case "row":
				row = make([]string, 0)
			case "c":
				inCell = true
				cellType = ""
				cellValue.Reset()
				for _, attribute := range value.Attr {
					if attribute.Name.Local == "t" {
						cellType = attribute.Value
					}
				}
			case "v", "t":
				if inCell {
					var text string
					if err := decoder.DecodeElement(&text, &value); err != nil {
						return "", err
					}
					cellValue.WriteString(text)
				}
			}
		case xml.EndElement:
			switch value.Name.Local {
			case "c":
				text := cellValue.String()
				if cellType == "s" {
					index, err := strconv.Atoi(text)
					if err != nil || index < 0 || index >= len(shared) {
						return "", fmt.Errorf("rag: invalid shared string index %q", text)
					}
					text = shared[index]
				}
				row = append(row, text)
				inCell = false
			case "row":
				if len(row) > 0 {
					lines = append(lines, strings.Join(row, " | "))
				}
			}
		}
	}
}

// boundedOutput prevents document parsers from exhausting process memory.
type boundedOutput struct{ bytes.Buffer }

func (output *boundedOutput) Write(data []byte) (int, error) {
	if output.Len()+len(data) > 32<<20 {
		return 0, fmt.Errorf("rag: extracted text exceeds 32 MiB")
	}
	return output.Buffer.Write(data)
}

// OCRParser extracts text from scanned images using a local Tesseract executable.
type OCRParser struct {
	Binary    string
	Languages string
}

func (parser OCRParser) Parse(ctx context.Context, _ string, data []byte) (string, error) {
	binary := parser.Binary
	if binary == "" {
		var err error
		binary, err = exec.LookPath("tesseract")
		if err != nil {
			return "", fmt.Errorf("rag: image OCR requires Tesseract: %w", err)
		}
	}
	languages := parser.Languages
	if languages == "" {
		languages = "eng"
	}
	command := exec.CommandContext(ctx, binary, "stdin", "stdout", "-l", languages)
	command.Stdin = bytes.NewReader(data)
	var output boundedOutput
	command.Stdout = &output
	if err := command.Run(); err != nil {
		return "", fmt.Errorf("rag: image OCR failed: %w", err)
	}
	return strings.TrimSpace(output.String()), nil
}
