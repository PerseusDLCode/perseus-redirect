// Package data embeds the Perseus-to-CTS mapping into the binary, so a
// deployed server can never lose or mismatch it. Regenerate the CSV from the
// spreadsheet with tools/export_mapping.py.
package data

import _ "embed"

//go:embed perseus-mapping.csv
var MappingCSV []byte
