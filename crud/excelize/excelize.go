package excelize

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"

	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/crud"
	xlsx "github.com/xuri/excelize/v2"
)

func init() {
	crud.RegisterStreamExportFormat("xlsx", workbookMIME, streamWorkbook)
	crud.RegisterImportFormat("xlsx", Decode)
}

const workbookMIME = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

// Encode retains the byte-oriented API for callers that already have a table.
func Encode(table crud.ExportTable) ([]byte, string, error) {
	var buf bytes.Buffer
	if err := streamWorkbook(&buf, func(visit func(crud.ExportTable) error) error { return visit(table) }); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), workbookMIME, nil
}

func streamWorkbook(w io.Writer, batches crud.ExportBatches) error {
	file := xlsx.NewFile()
	defer file.Close()
	stream, err := file.NewStreamWriter(file.GetSheetName(0))
	if err != nil {
		return err
	}
	rowIndex := 0
	appendRow := func(values []any) error {
		rowIndex++
		cell, err := xlsx.CoordinatesToCellName(1, rowIndex)
		if err != nil {
			return err
		}
		return stream.SetRow(cell, values)
	}
	if err := batches(func(table crud.ExportTable) error {
		if rowIndex == 0 {
			headers := make([]any, len(table.Headers))
			for i, header := range table.Headers {
				headers[i] = crud.SafeExportValue(header)
			}
			if err := appendRow(headers); err != nil {
				return err
			}
		}
		for _, row := range table.Rows {
			values := make([]any, len(row))
			for i, val := range row {
				values[i] = crud.SafeExportValue(val)
			}
			if err := appendRow(values); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if err := stream.Flush(); err != nil {
		return err
	}
	// Excelize otherwise stages the complete archive in WriteToBuffer.
	// Send the ZIP entries directly to the response or export file instead.
	file.SetZipWriter(func(io.Writer) xlsx.ZipWriter { return zip.NewWriter(w) })
	return file.Write(io.Discard)
}

// Decode reads import rows from an XLSX workbook.
func Decode(reader io.Reader) ([]*crud.ImportRow, error) {
	file, err := xlsx.OpenReader(reader)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	sheet := file.GetSheetName(0)
	rawRows, err := file.GetRows(sheet)
	if err != nil {
		return nil, err
	}
	if len(rawRows) == 0 {
		return nil, nil
	}
	headers := rawRows[0]
	rows := make([]*crud.ImportRow, 0, len(rawRows)-1)
	for rowIndex, record := range rawRows[1:] {
		data := make(core.Map)
		for i, header := range headers {
			if i < len(record) {
				data[strings.TrimSpace(header)] = record[i]
			}
		}
		rows = append(rows, crud.NewImportRow(rowIndex+2, data))
	}
	return rows, nil
}
