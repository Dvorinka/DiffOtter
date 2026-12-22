// Package migrations embeds DiffOtter's ordered SQL schema migrations.
package migrations

import (
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strings"
)

// FS holds all SQL migrations embedded into the binary.
//
//go:embed *.sql
var FS embed.FS

// Files returns embedded migration filenames sorted ascending.
func Files() ([]string, error) {
	entries, err := fs.Glob(FS, "*.sql")
	if err != nil {
		return nil, fmt.Errorf("list embedded migrations: %w", err)
	}
	sort.Strings(entries)
	return entries, nil
}

// UpStatements extracts the executable SQL statements from the goose Up
// section of filename.
func UpStatements(filename string) ([]string, error) {
	data, err := FS.ReadFile(filename)
	if err != nil {
		return nil, fmt.Errorf("read migration %s: %w", filename, err)
	}
	text := string(data)
	start := strings.Index(text, "-- +goose Up")
	if start < 0 {
		return nil, fmt.Errorf("migration %s has no Up section", filename)
	}
	text = text[start+len("-- +goose Up"):]
	if end := strings.Index(text, "-- +goose Down"); end >= 0 {
		text = text[:end]
	}
	var stmts []string
	for _, raw := range strings.Split(text, ";") {
		var kept []string
		for _, line := range strings.Split(raw, "\n") {
			if trimmed := strings.TrimSpace(line); trimmed != "" && !strings.HasPrefix(trimmed, "--") {
				kept = append(kept, line)
			}
		}
		if len(kept) > 0 {
			stmts = append(stmts, strings.Join(kept, "\n"))
		}
	}
	return stmts, nil
}
