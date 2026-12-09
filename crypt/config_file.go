package crypt

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

type appSecretFile struct {
	Secret          string   `toml:"secret"`
	PreviousSecrets []string `toml:"previous_secrets"`
}

func readAppSecretFile(path string) (appSecretFile, []byte, error) {
	var parsed appSecretFile
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return parsed, nil, nil
	}
	if err != nil {
		return parsed, nil, err
	}
	if len(strings.TrimSpace(string(raw))) > 0 {
		if _, err := toml.Decode(string(raw), &parsed); err != nil {
			return parsed, raw, fmt.Errorf("crypt: parse %s: %w", path, err)
		}
	}
	return parsed, raw, nil
}

// UpdateConfigFile atomically writes or updates top-level `secret` (and optional
// `previous_secrets`) in a TOML config file (typically config/app.toml) with 0600 permissions.
//
// Existing comments and [section] tables are preserved, and top-level keys are always placed
// before the first [section] header so they never fall inside a table.
// Pass previous == nil to leave any existing `previous_secrets` entry untouched; pass a non-nil
// slice (including an empty slice) to replace or remove `previous_secrets`.
func UpdateConfigFile(path, secret string, previous []string) error {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return ErrEmptyKey
	}
	_, existing, err := readAppSecretFile(path)
	if err != nil {
		return err
	}
	updated := upsertTopLevelSecrets(string(existing), secret, previous)
	var verify appSecretFile
	if _, err := toml.Decode(updated, &verify); err != nil {
		return fmt.Errorf("crypt: verify updated TOML: %w", err)
	}
	return writeFileAtomic(path, []byte(updated), 0o600)
}

func upsertTopLevelSecrets(content, secret string, previous []string) string {
	updatePrev := previous != nil
	secretLine := fmt.Sprintf("secret = %s", strconv.Quote(secret))
	prevLine := formatPreviousSecretsLine(previous)

	if strings.TrimSpace(content) == "" {
		var b strings.Builder
		b.WriteString(secretLine)
		b.WriteByte('\n')
		if updatePrev && prevLine != "" {
			b.WriteString(prevLine)
			b.WriteByte('\n')
		}
		return b.String()
	}

	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}

	// Find the boundary of the top-level section (before the first [table] header).
	firstTable := len(lines)
	for i, line := range lines {
		if isTOMLTableHeader(line) {
			firstTable = i
			break
		}
	}

	top := lines[:firstTable]
	rest := lines[firstTable:]

	var nextTop []string
	secretWritten := false
	prevWritten := false

	for i := 0; i < len(top); i++ {
		line := top[i]
		key, ok := topLevelTOMLKey(line)
		if ok && key == "secret" {
			if !secretWritten {
				nextTop = append(nextTop, secretLine)
				secretWritten = true
			}
			continue
		}
		if ok && key == "previous_secrets" && updatePrev {
			// Skip multi-line array continuation lines if present.
			i = skipMultilineArray(top, i)
			if !prevWritten && prevLine != "" {
				nextTop = append(nextTop, prevLine)
				prevWritten = true
			}
			continue
		}
		nextTop = append(nextTop, line)
	}

	var insertions []string
	if !secretWritten {
		insertions = append(insertions, secretLine)
	}
	if updatePrev && !prevWritten && prevLine != "" {
		insertions = append(insertions, prevLine)
	}

	if len(insertions) > 0 {
		// Insert after leading comment/blank header or right before the first table.
		insertAt := len(nextTop)
		for insertAt > 0 && strings.TrimSpace(nextTop[insertAt-1]) == "" {
			insertAt--
		}
		head := append([]string{}, nextTop[:insertAt]...)
		tail := append([]string{}, nextTop[insertAt:]...)
		head = append(head, insertions...)
		if len(rest) > 0 && len(tail) == 0 {
			head = append(head, "")
		}
		nextTop = append(head, tail...)
	}

	outLines := append(nextTop, rest...)
	return strings.Join(outLines, "\n") + "\n"
}

func formatPreviousSecretsLine(previous []string) string {
	var cleaned []string
	for _, item := range previous {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			cleaned = append(cleaned, strconv.Quote(trimmed))
		}
	}
	if len(cleaned) == 0 {
		return ""
	}
	return "previous_secrets = [" + strings.Join(cleaned, ", ") + "]"
}

func isTOMLTableHeader(line string) bool {
	trimmed := strings.TrimSpace(line)
	return strings.HasPrefix(trimmed, "[") && !strings.HasPrefix(trimmed, "#")
}

func topLevelTOMLKey(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "[") {
		return "", false
	}
	idx := strings.IndexByte(trimmed, '=')
	if idx <= 0 {
		return "", false
	}
	key := strings.TrimSpace(trimmed[:idx])
	return key, key != ""
}

func skipMultilineArray(lines []string, start int) int {
	idx := strings.IndexByte(lines[start], '=')
	if idx < 0 {
		return start
	}
	value := stripTOMLComment(lines[start][idx+1:])
	depth := strings.Count(value, "[") - strings.Count(value, "]")
	i := start
	for depth > 0 && i+1 < len(lines) {
		i++
		part := stripTOMLComment(lines[i])
		depth += strings.Count(part, "[") - strings.Count(part, "]")
	}
	return i
}

func stripTOMLComment(s string) string {
	inDouble := false
	inSingle := false
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			escaped = false
			continue
		}
		if inDouble {
			if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inDouble = false
			}
			continue
		}
		if inSingle {
			if ch == '\'' {
				inSingle = false
			}
			continue
		}
		if ch == '"' {
			inDouble = true
		} else if ch == '\'' {
			inSingle = true
		} else if ch == '#' {
			return s[:i]
		}
	}
	return s
}

func writeFileAtomic(path string, content []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".crypt-*")
	if err != nil {
		return err
	}
	tmpName := file.Name()
	defer os.Remove(tmpName)
	if err := file.Chmod(perm); err != nil {
		_ = file.Close()
		return err
	}
	if _, err := file.Write(content); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
